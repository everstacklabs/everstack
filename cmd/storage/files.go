package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	storagev1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/storage/v1"
	"github.com/google/uuid"
	"github.com/spf13/cobra"
)

const (
	defaultFileLimit      = 50
	maxFilePageSize       = 100
	transferDialTimeout   = 30 * time.Second
	transferTLSTimeout    = 30 * time.Second
	transferHeaderTimeout = 30 * time.Second
	transferIdleTimeout   = 60 * time.Second
)

type objectView struct {
	ID          string `json:"id" yaml:"id"`
	Name        string `json:"name" yaml:"name"`
	SizeBytes   int64  `json:"size_bytes" yaml:"size_bytes"`
	ContentType string `json:"content_type" yaml:"content_type"`
	Purpose     string `json:"purpose" yaml:"purpose"`
	CreatedAt   string `json:"created_at,omitempty" yaml:"created_at,omitempty"`
}

type fileDownloadView struct {
	ID    string `json:"id" yaml:"id"`
	Path  string `json:"path" yaml:"path"`
	Bytes int64  `json:"bytes" yaml:"bytes"`
}

type fileURLView struct {
	ID               string `json:"id" yaml:"id"`
	URL              string `json:"url" yaml:"url"`
	ExpiresInSeconds int64  `json:"expires_in_seconds" yaml:"expires_in_seconds"`
}

func newFilesCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "files",
		Short:   "Upload, download and manage stored files",
		Long:    "Stored files are datasets, artifacts, uploads, evaluation results, and voice audio managed through Everstack object storage.",
		Example: "  evs storage files list\n  evs storage files upload ./dataset.json --purpose dataset\n  evs storage files download object-123",
	}
	cmd.AddCommand(newFilesListCmd(), newFilesUploadCmd(), newFilesDownloadCmd(), newFilesURLCmd(), newFilesDeleteCmd())
	for _, sub := range cmd.Commands() {
		sub.SilenceUsage = true
		sub.SilenceErrors = true
	}
	return cmd
}

func newFilesListCmd() *cobra.Command {
	var purposeValue string
	var limit int
	cmd := &cobra.Command{
		Use:     "list",
		Short:   "List stored files",
		Long:    "List ready stored files, optionally filtered by their purpose.",
		Example: "  evs storage files list\n  evs storage files list --purpose upload --limit 100\n  evs storage files list -o json",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if limit <= 0 {
				return errors.New("limit must be greater than zero")
			}
			purpose, err := parsePurposeFilter(purposeValue)
			if err != nil {
				return err
			}
			factory, session, err := newFactory(cmd)
			if err != nil {
				return err
			}

			objects := make([]*storagev1.StorageObject, 0, limit)
			token := ""
			seenTokens := make(map[string]struct{})
			for len(objects) < limit {
				remaining := limit - len(objects)
				pageSize := remaining
				if pageSize > maxFilePageSize {
					pageSize = maxFilePageSize
				}
				resp, err := factory.Storage().ListObjects(cmd.Context(), connect.NewRequest(&storagev1.ListObjectsRequest{
					TenantId:  session.TenantID,
					Purpose:   purpose,
					PageSize:  int32(pageSize),
					PageToken: token,
				}))
				if err != nil {
					return cmdutil.MapError(err)
				}
				page := resp.Msg.GetObjects()
				if len(page) > remaining {
					page = page[:remaining]
				}
				objects = append(objects, page...)
				next := resp.Msg.GetNextPageToken()
				if next == "" || len(objects) >= limit {
					break
				}
				if next == token {
					return errors.New("storage service returned a repeated page token")
				}
				if _, exists := seenTokens[next]; exists {
					return errors.New("storage service returned a repeated page token")
				}
				seenTokens[next] = struct{}{}
				token = next
			}

			views := make([]objectView, 0, len(objects))
			for _, object := range objects {
				views = append(views, viewObject(object))
			}
			if handled, err := cmdutil.PrintStructured(cmd, map[string]any{"objects": views}); handled || err != nil {
				return err
			}
			if len(views) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "No stored files found.")
				return nil
			}
			printer, err := cmdutil.Printer(cmd)
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(views))
			for _, item := range views {
				created := item.CreatedAt
				if created == "" {
					created = "-"
				}
				rows = append(rows, []string{item.ID, item.Name, humanBytes(item.SizeBytes), item.ContentType, item.Purpose, created})
			}
			printer.Table([]string{"ID", "NAME", "SIZE", "TYPE", "PURPOSE", "CREATED"}, rows)
			return nil
		},
	}
	cmd.Flags().StringVar(&purposeValue, "purpose", "", "filter by purpose: upload, dataset, artifact, eval-result, or voice-audio")
	cmd.Flags().IntVar(&limit, "limit", defaultFileLimit, "maximum number of files to return")
	return cmd
}

func newFilesUploadCmd() *cobra.Command {
	var purposeValue, contentType, storageID string
	cmd := &cobra.Command{
		Use:     "upload <path>",
		Short:   "Upload a file",
		Long:    "Upload one regular file directly to object storage, then ask Everstack to verify its size and SHA-256 checksum.",
		Example: "  evs storage files upload ./report.pdf\n  evs storage files upload ./dataset.json --purpose dataset\n  evs storage files upload ./audio.wav --purpose voice-audio --content-type audio/wav",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			purpose, err := parsePurpose(purposeValue)
			if err != nil {
				return err
			}
			file, err := inspectLocalFile(args[0])
			if err != nil {
				return err
			}
			if contentType == "" {
				contentType = mime.TypeByExtension(strings.ToLower(filepath.Ext(file.name)))
				if contentType == "" {
					contentType = "application/octet-stream"
				}
			}
			factory, session, err := newFactory(cmd)
			if err != nil {
				return err
			}
			presigned, err := factory.Storage().GetPresignedUploadURL(cmd.Context(), connect.NewRequest(&storagev1.GetPresignedUploadURLRequest{
				TenantId:               session.TenantID,
				Filename:               file.name,
				ContentType:            contentType,
				SizeBytes:              file.size,
				Purpose:                purpose,
				ConfigId:               storageID,
				IdempotencyKey:         uuid.NewString(),
				ExpectedChecksumSha256: file.checksum,
			}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			if presigned.Msg.GetUploadUrl() == "" || presigned.Msg.GetObjectId() == "" {
				return errors.New("storage service did not return an upload capability")
			}
			progress := cmdutil.StartProgress(cmd, "Uploading file")
			defer progress.Stop()
			if err := putFile(cmd, presigned.Msg.GetUploadUrl(), presigned.Msg.GetHeaders(), file); err != nil {
				return err
			}
			progress.Update("Verifying upload")
			completed, err := factory.Storage().CompleteUpload(cmd.Context(), connect.NewRequest(&storagev1.CompleteUploadRequest{
				TenantId:       session.TenantID,
				ObjectId:       presigned.Msg.GetObjectId(),
				ChecksumSha256: file.checksum,
				SizeBytes:      file.size,
			}))
			progress.Stop()
			if err != nil {
				return cmdutil.MapError(err)
			}
			object := completed.Msg.GetObject()
			if object == nil {
				object = &storagev1.StorageObject{Id: presigned.Msg.GetObjectId(), Filename: file.name, SizeBytes: file.size, ContentType: contentType, Purpose: purpose}
			}
			if handled, err := cmdutil.PrintStructured(cmd, viewObject(object)); handled || err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Uploaded %s (%s) as %s\n", file.name, humanBytes(file.size), presigned.Msg.GetObjectId())
			cmdutil.Next(cmd, "storage", "files", "list")
			return nil
		},
	}
	cmd.Flags().StringVar(&purposeValue, "purpose", "upload", "file purpose: upload, dataset, artifact, eval-result, or voice-audio")
	cmd.Flags().StringVar(&contentType, "content-type", "", "file content type (detected from the extension by default)")
	cmd.Flags().StringVar(&storageID, "storage", "", "storage configuration ID")
	return cmd
}

func newFilesDownloadCmd() *cobra.Command {
	var destination string
	var force bool
	cmd := &cobra.Command{
		Use:     "download <object-id>",
		Short:   "Download a stored file",
		Long:    "Download one stored object to a local file using an atomic replacement after a complete transfer.",
		Example: "  evs storage files download object-123\n  evs storage files download object-123 --to .\n  evs storage files download object-123 --to report.pdf --force",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			transferContext, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			cmd.SetContext(transferContext)
			factory, session, err := newFactory(cmd)
			if err != nil {
				return err
			}
			resolved, objectSize, checksum, err := resolveDownloadDestination(cmd, factory.Storage(), session.TenantID, args[0], destination)
			if err != nil {
				return err
			}
			if !force {
				if _, err := os.Lstat(resolved); err == nil {
					return fmt.Errorf("destination %s already exists; use --force to overwrite it", resolved)
				} else if !os.IsNotExist(err) {
					return fmt.Errorf("inspect download destination: %w", err)
				}
			}
			presigned, err := factory.Storage().GetPresignedDownloadURL(cmd.Context(), connect.NewRequest(&storagev1.GetPresignedDownloadURLRequest{
				TenantId: session.TenantID,
				ObjectId: args[0],
			}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			if presigned.Msg.GetDownloadUrl() == "" {
				return errors.New("storage service did not return a download capability")
			}
			progress := cmdutil.StartProgress(cmd, "Downloading file")
			bytesDownloaded, err := downloadFile(cmd, presigned.Msg.GetDownloadUrl(), resolved, objectSize, checksum, force)
			progress.Stop()
			if err != nil {
				return err
			}
			if handled, err := cmdutil.PrintStructured(cmd, fileDownloadView{ID: args[0], Path: resolved, Bytes: bytesDownloaded}); handled || err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Downloaded %s to %s\n", args[0], resolved)
			return nil
		},
	}
	cmd.Flags().StringVar(&destination, "to", "", "destination file or existing directory")
	cmd.Flags().BoolVar(&force, "force", false, "overwrite an existing destination file")
	return cmd
}

func newFilesURLCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "url <object-id>",
		Short:   "Create a temporary download link",
		Long:    "Create a presigned download link for one stored object. Anyone who receives the link can download the file until it expires.",
		Example: "  evs storage files url object-123",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			factory, session, err := newFactory(cmd)
			if err != nil {
				return err
			}
			resp, err := factory.Storage().GetPresignedDownloadURL(cmd.Context(), connect.NewRequest(&storagev1.GetPresignedDownloadURLRequest{
				TenantId: session.TenantID,
				ObjectId: args[0],
			}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			if resp.Msg.GetDownloadUrl() == "" {
				return errors.New("storage service did not return a download capability")
			}
			validated, err := validatePresignedURL(resp.Msg.GetDownloadUrl())
			if err != nil {
				return err
			}
			if handled, err := cmdutil.PrintStructured(cmd, fileURLView{ID: args[0], URL: validated.String(), ExpiresInSeconds: resp.Msg.GetExpiresInSeconds()}); handled || err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), validated.String())
			fmt.Fprintf(cmd.ErrOrStderr(), "Link valid for %s; anyone with the link can download the file.\n", (time.Duration(resp.Msg.GetExpiresInSeconds()) * time.Second).String())
			return nil
		},
	}
}

func newFilesDeleteCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "delete <object-id>",
		Short:   "Delete a stored file",
		Long:    "Delete one stored object and its provider bytes.",
		Example: "  evs storage files delete object-123\n  evs --yes storage files delete object-123",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !cmdutil.Confirm(cmd, fmt.Sprintf("Delete stored file %q?", args[0])) {
				return errors.New("stored file deletion cancelled")
			}
			factory, session, err := newFactory(cmd)
			if err != nil {
				return err
			}
			resp, err := factory.Storage().DeleteObject(cmd.Context(), connect.NewRequest(&storagev1.DeleteObjectRequest{
				TenantId: session.TenantID,
				ObjectId: args[0],
			}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			out := map[string]any{"deleted": args[0], "state": formatUploadState(resp.Msg.GetState())}
			if handled, err := cmdutil.PrintStructured(cmd, out); handled || err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Deleted stored file %q.\n", args[0])
			return nil
		},
	}
}

type localUploadFile struct {
	path     string
	name     string
	size     int64
	checksum string
}

func inspectLocalFile(path string) (localUploadFile, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return localUploadFile{}, fmt.Errorf("inspect upload file: %w", err)
	}
	if !info.Mode().IsRegular() {
		return localUploadFile{}, fmt.Errorf("%s is not a regular file", path)
	}
	file, err := os.Open(path)
	if err != nil {
		return localUploadFile{}, fmt.Errorf("open upload file: %w", err)
	}
	defer file.Close()
	hash := sha256.New()
	size, err := io.Copy(hash, file)
	if err != nil {
		return localUploadFile{}, fmt.Errorf("hash upload file: %w", err)
	}
	if size != info.Size() {
		return localUploadFile{}, errors.New("upload file changed while its checksum was computed")
	}
	return localUploadFile{
		path:     path,
		name:     filepath.Base(path),
		size:     size,
		checksum: hex.EncodeToString(hash.Sum(nil)),
	}, nil
}

func putFile(cmd *cobra.Command, uploadURL string, headers map[string]string, file localUploadFile) error {
	info, err := os.Lstat(file.path)
	if err != nil || !info.Mode().IsRegular() || info.Size() != file.size {
		return errors.New("upload file changed after its checksum was computed")
	}
	validated, err := validatePresignedURL(uploadURL)
	if err != nil {
		return err
	}
	transferContext, cancel := context.WithCancel(cmd.Context())
	defer cancel()
	var body io.ReadCloser = http.NoBody
	if file.size > 0 {
		body, err = os.Open(file.path)
		if err != nil {
			return errors.New("open upload file for transfer")
		}
		defer body.Close()
	}
	var watchdog *idleWatchdog
	if file.size > 0 {
		watchdog = newIdleWatchdog(transferIdleTimeout, cancel)
		body = &watchdogReadCloser{ReadCloser: body, watchdog: watchdog}
		defer watchdog.Stop()
	}
	req, err := http.NewRequestWithContext(transferContext, http.MethodPut, validated.String(), body)
	if err != nil {
		return errors.New("prepare upload request")
	}
	req.ContentLength = file.size
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	transferClient := newTransferClient(req.URL)
	defer transferClient.CloseIdleConnections()
	resp, err := transferClient.Do(req)
	if err != nil {
		if watchdog != nil && watchdog.TimedOut() {
			return fmt.Errorf("upload %s: timed out uploading data", file.name)
		}
		if isTimeout(err) {
			return fmt.Errorf("upload %s: timed out during connection or response headers", file.name)
		}
		return fmt.Errorf("upload %s: transfer failed", file.name)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
		return fmt.Errorf("upload %s: server returned %s", file.name, httpStatus(resp.StatusCode))
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
	return nil
}

type storageObjectClient interface {
	GetUploadStatus(context.Context, *connect.Request[storagev1.GetUploadStatusRequest]) (*connect.Response[storagev1.GetUploadStatusResponse], error)
}

func resolveDownloadDestination(cmd *cobra.Command, storageClient storageObjectClient, tenantID, objectID, destination string) (string, int64, string, error) {
	object, err := findObject(cmd, storageClient, tenantID, objectID)
	if err != nil {
		return "", 0, "", err
	}
	if destination != "" {
		info, err := os.Stat(destination)
		if err == nil && !info.IsDir() {
			return destination, object.GetSizeBytes(), object.GetChecksumSha256(), nil
		}
		if err != nil && !os.IsNotExist(err) {
			return "", 0, "", fmt.Errorf("inspect download destination: %w", err)
		}
		if os.IsNotExist(err) {
			return destination, object.GetSizeBytes(), object.GetChecksumSha256(), nil
		}
	}

	name, err := safeObjectFilename(object.GetFilename())
	if err != nil {
		return "", 0, "", err
	}
	if destination == "" {
		return name, object.GetSizeBytes(), object.GetChecksumSha256(), nil
	}
	return filepath.Join(destination, name), object.GetSizeBytes(), object.GetChecksumSha256(), nil
}

func findObject(cmd *cobra.Command, storageClient storageObjectClient, tenantID, objectID string) (*storagev1.StorageObject, error) {
	resp, err := storageClient.GetUploadStatus(cmd.Context(), connect.NewRequest(&storagev1.GetUploadStatusRequest{TenantId: tenantID, ObjectId: objectID}))
	if err != nil {
		return nil, cmdutil.MapError(err)
	}
	upload := resp.Msg.GetUpload()
	if upload == nil || upload.GetFilename() == "" {
		return nil, errors.New("storage service did not return stored file metadata")
	}
	size := upload.GetActualSizeBytes()
	checksum := upload.GetActualChecksumSha256()
	if checksum == "" {
		checksum = upload.GetExpectedChecksumSha256()
		if size == 0 && upload.GetExpectedSizeBytes() != 0 {
			size = upload.GetExpectedSizeBytes()
		}
	}
	return &storagev1.StorageObject{Id: objectID, Filename: upload.GetFilename(), SizeBytes: size, ChecksumSha256: checksum}, nil
}

func safeObjectFilename(filename string) (string, error) {
	if strings.Contains(filename, ":") || strings.IndexFunc(filename, unicode.IsControl) >= 0 {
		return "", fmt.Errorf("stored object has unsafe filename %q; pass --to with a safe file path", filename)
	}
	normalized := strings.ReplaceAll(filename, "\\", "/")
	name := path.Base(normalized)
	stem := strings.ToUpper(strings.SplitN(name, ".", 2)[0])
	reserved := stem == "CON" || stem == "PRN" || stem == "AUX" || stem == "NUL" ||
		(len(stem) == 4 && (strings.HasPrefix(stem, "COM") || strings.HasPrefix(stem, "LPT")) && stem[3] >= '1' && stem[3] <= '9')
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\\:`) || strings.HasPrefix(name, "-") || strings.HasPrefix(name, ".") || reserved || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return "", fmt.Errorf("stored object has unsafe filename %q; pass --to with a safe file path", filename)
	}
	return name, nil
}

func downloadFile(cmd *cobra.Command, downloadURL, destination string, size int64, checksum string, force bool) (int64, error) {
	return downloadFileWithIdleTimeoutResult(cmd, downloadURL, destination, size, checksum, force, transferIdleTimeout)
}

func downloadFileWithIdleTimeout(cmd *cobra.Command, downloadURL, destination string, size int64, checksum string, force bool, idleTimeout time.Duration) error {
	_, err := downloadFileWithIdleTimeoutResult(cmd, downloadURL, destination, size, checksum, force, idleTimeout)
	return err
}

func downloadFileWithIdleTimeoutResult(cmd *cobra.Command, downloadURL, destination string, size int64, checksum string, force bool, idleTimeout time.Duration) (int64, error) {
	validated, err := validatePresignedURL(downloadURL)
	if err != nil {
		return 0, err
	}
	transferContext, cancel := context.WithCancel(cmd.Context())
	defer cancel()
	req, err := http.NewRequestWithContext(transferContext, http.MethodGet, validated.String(), nil)
	if err != nil {
		return 0, errors.New("prepare download request")
	}
	client := newTransferClient(req.URL)
	defer client.CloseIdleConnections()
	resp, err := client.Do(req)
	if err != nil {
		if isTimeout(err) {
			return 0, errors.New("download timed out during connection or response headers")
		}
		return 0, errors.New("download transfer failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
		return 0, fmt.Errorf("download server returned %s", httpStatus(resp.StatusCode))
	}

	directory := filepath.Dir(destination)
	temporary, err := createDownloadTemp(directory)
	if err != nil {
		return 0, fmt.Errorf("create temporary download file: %w", err)
	}
	temporaryPath := temporary.Name()
	defer func() {
		_ = temporary.Close()
		_ = os.Remove(temporaryPath)
	}()

	watchdog := newIdleWatchdog(idleTimeout, cancel)
	defer watchdog.Stop()
	reader := io.Reader(&watchdogReader{Reader: resp.Body, watchdog: watchdog})
	if size >= 0 {
		reader = io.LimitReader(reader, size+1)
	}
	hash := sha256.New()
	copied, err := io.Copy(io.MultiWriter(temporary, hash), reader)
	watchdog.Stop()
	if err != nil {
		if watchdog.TimedOut() {
			return 0, errors.New("download timed out downloading data")
		}
		return 0, errors.New("download transfer failed")
	}
	if size >= 0 && copied != size {
		return 0, fmt.Errorf("download size mismatch: expected %d bytes, received %d", size, copied)
	}
	if checksum != "" {
		actual := hex.EncodeToString(hash.Sum(nil))
		if !strings.EqualFold(actual, strings.TrimSpace(checksum)) {
			return 0, errors.New("download checksum mismatch")
		}
	}
	if err := temporary.Sync(); err != nil {
		return 0, fmt.Errorf("sync downloaded file: %w", err)
	}
	if err := temporary.Close(); err != nil {
		return 0, fmt.Errorf("close downloaded file: %w", err)
	}
	if force {
		if err := os.Rename(temporaryPath, destination); err != nil {
			return 0, fmt.Errorf("replace download destination: %w", err)
		}
		return copied, nil
	}
	if err := os.Link(temporaryPath, destination); err != nil {
		if os.IsExist(err) {
			return 0, fmt.Errorf("destination %s already exists; use --force to overwrite it", destination)
		}
		return 0, fmt.Errorf("publish download destination: %w", err)
	}
	if err := os.Remove(temporaryPath); err != nil {
		return 0, fmt.Errorf("remove temporary download file: %w", err)
	}
	return copied, nil
}

func createDownloadTemp(directory string) (*os.File, error) {
	for range 10 {
		name := filepath.Join(directory, ".evs-download-"+uuid.NewString())
		file, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o666)
		if err == nil {
			return file, nil
		}
		if !os.IsExist(err) {
			return nil, err
		}
	}
	return nil, errors.New("could not allocate a unique temporary filename")
}

func newTransferClient(original *url.URL) *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = (&net.Dialer{Timeout: transferDialTimeout, KeepAlive: 30 * time.Second}).DialContext
	transport.TLSHandshakeTimeout = transferTLSTimeout
	transport.ResponseHeaderTimeout = transferHeaderTimeout
	return &http.Client{
		Transport:     transport,
		CheckRedirect: transferRedirectPolicy(original),
	}
}

type idleWatchdog struct {
	mu       sync.Mutex
	timer    *time.Timer
	timeout  time.Duration
	cancel   context.CancelFunc
	stopped  bool
	timedOut atomic.Bool
}

func newIdleWatchdog(timeout time.Duration, cancel context.CancelFunc) *idleWatchdog {
	watchdog := &idleWatchdog{timeout: timeout, cancel: cancel}
	watchdog.timer = time.AfterFunc(timeout, func() {
		watchdog.mu.Lock()
		defer watchdog.mu.Unlock()
		if watchdog.stopped {
			return
		}
		watchdog.timedOut.Store(true)
		watchdog.cancel()
	})
	return watchdog
}

func (w *idleWatchdog) Progress() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.stopped {
		w.timer.Reset(w.timeout)
	}
}

func (w *idleWatchdog) Stop() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.stopped {
		w.stopped = true
		w.timer.Stop()
	}
}

func (w *idleWatchdog) TimedOut() bool { return w.timedOut.Load() }

type watchdogReader struct {
	io.Reader
	watchdog *idleWatchdog
}

func (r *watchdogReader) Read(buffer []byte) (int, error) {
	count, err := r.Reader.Read(buffer)
	if count > 0 {
		r.watchdog.Progress()
	}
	if err == io.EOF {
		r.watchdog.Stop()
	}
	return count, err
}

type watchdogReadCloser struct {
	io.ReadCloser
	watchdog *idleWatchdog
}

func (r *watchdogReadCloser) Read(buffer []byte) (int, error) {
	count, err := r.ReadCloser.Read(buffer)
	if count > 0 {
		r.watchdog.Progress()
	}
	if err == io.EOF {
		r.watchdog.Stop()
	}
	return count, err
}

func isTimeout(err error) bool {
	var netError net.Error
	return errors.As(err, &netError) && netError.Timeout()
}

func validatePresignedURL(value string) (*url.URL, error) {
	parsed, err := url.Parse(value)
	if err != nil || parsed.Host == "" {
		return nil, errors.New("storage service returned an invalid presigned URL")
	}
	if strings.EqualFold(parsed.Scheme, "https") {
		return parsed, nil
	}
	if strings.EqualFold(parsed.Scheme, "http") && isLocalhost(parsed.Hostname()) {
		return parsed, nil
	}
	if strings.EqualFold(parsed.Scheme, "http") {
		return nil, errors.New("refusing a presigned URL that uses plain HTTP for a non-loopback host")
	}
	return nil, errors.New("storage service returned a presigned URL with an unsupported scheme")
}

func transferRedirectPolicy(_ *url.URL) func(*http.Request, []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		if strings.EqualFold(req.URL.Scheme, "https") {
			return nil
		}
		if strings.EqualFold(req.URL.Scheme, "http") && isLocalhost(req.URL.Hostname()) {
			return nil
		}
		return errors.New("refusing to follow an insecure redirect")
	}
}

func isLocalhost(host string) bool {
	return strings.EqualFold(host, "localhost") || host == "127.0.0.1" || host == "::1"
}

func httpStatus(code int) string {
	status := http.StatusText(code)
	if status == "" {
		return fmt.Sprint(code)
	}
	return fmt.Sprintf("%d %s", code, status)
}

func parsePurposeFilter(value string) (storagev1.ObjectPurpose, error) {
	if strings.TrimSpace(value) == "" {
		return storagev1.ObjectPurpose_OBJECT_PURPOSE_UNSPECIFIED, nil
	}
	return parsePurpose(value)
}

func parsePurpose(value string) (storagev1.ObjectPurpose, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "upload":
		return storagev1.ObjectPurpose_OBJECT_PURPOSE_UPLOAD, nil
	case "dataset":
		return storagev1.ObjectPurpose_OBJECT_PURPOSE_DATASET, nil
	case "artifact":
		return storagev1.ObjectPurpose_OBJECT_PURPOSE_ARTIFACT, nil
	case "eval-result":
		return storagev1.ObjectPurpose_OBJECT_PURPOSE_EVAL_RESULT, nil
	case "voice-audio":
		return storagev1.ObjectPurpose_OBJECT_PURPOSE_VOICE_AUDIO, nil
	default:
		return storagev1.ObjectPurpose_OBJECT_PURPOSE_UNSPECIFIED, fmt.Errorf("unsupported purpose %q; use upload, dataset, artifact, eval-result, or voice-audio", value)
	}
}

func viewObject(object *storagev1.StorageObject) objectView {
	if object == nil {
		return objectView{}
	}
	created := ""
	if object.GetCreatedAt() != nil && object.GetCreatedAt().IsValid() {
		created = object.GetCreatedAt().AsTime().Format(time.RFC3339)
	}
	return objectView{
		ID:          object.GetId(),
		Name:        object.GetFilename(),
		SizeBytes:   object.GetSizeBytes(),
		ContentType: object.GetContentType(),
		Purpose:     formatPurpose(object.GetPurpose()),
		CreatedAt:   created,
	}
}

func formatPurpose(purpose storagev1.ObjectPurpose) string {
	return strings.ReplaceAll(strings.ToLower(strings.TrimPrefix(purpose.String(), "OBJECT_PURPOSE_")), "_", "-")
}

func formatUploadState(state storagev1.UploadState) string {
	return strings.ToLower(strings.TrimPrefix(state.String(), "UPLOAD_STATE_"))
}

func humanBytes(size int64) string {
	if size < 1024 {
		return fmt.Sprintf("%d B", size)
	}
	value := float64(size)
	units := []string{"KiB", "MiB", "GiB", "TiB", "PiB"}
	for _, unit := range units {
		value /= 1024
		if value < 1024 || unit == units[len(units)-1] {
			return fmt.Sprintf("%.1f %s", value, unit)
		}
	}
	return fmt.Sprintf("%d B", size)
}
