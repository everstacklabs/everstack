package apppreview

import (
	"context"
	"io"
	"net"
	"sync"
	"time"

	"github.com/go-rod/rod/lib/proto"
)

// Launch opens an isolated, one-use Chromium pipe. Close must unblock
// concurrent reads and writes and dispose of the browser.
type Launch func(context.Context) (io.ReadWriteCloser, error)

func Capture(ctx context.Context, origin, healthPath string, dial func(context.Context) (net.Conn, error), launch Launch) ([]byte, []byte, error) {
	reader, err := newReader(origin, dial)
	if err != nil {
		return nil, nil, err
	}
	if _, err := reader.get(ctx, origin+healthPath, 0); err != nil {
		return nil, nil, err
	}
	stream, err := launch(ctx)
	if err != nil {
		return nil, nil, errCapture
	}
	render, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	closeStream := sync.OnceFunc(func() { stream.Close() })
	defer closeStream()
	defer context.AfterFunc(render, closeStream)()
	p := newPipe(render, stream, reader)
	page, err := p.open(pageWidth, pageHeight)
	if err != nil {
		return nil, nil, errCapture
	}
	shot, err := p.screenshot(origin)
	if err != nil {
		return nil, nil, errCapture
	}
	// A missing, corrupt or slow icon cannot invalidate a good screenshot.
	icon, _ := p.icon(page)
	return shot, icon, nil
}

// New isolated context even on an entirely new pod. No permissions,
// downloads, file chooser, injected bindings or universal access.
func (p *pipe) open(w, h int) (proto.BrowserBrowserContextID, error) {
	p.session = ""
	ctx, err := (proto.TargetCreateBrowserContext{DisposeOnDetach: true}).Call(p)
	if err != nil || ctx.BrowserContextID == "" {
		return "", errCapture
	}
	id := ctx.BrowserContextID
	if err := (proto.BrowserGrantPermissions{BrowserContextID: id, Permissions: []proto.BrowserPermissionType{}}).Call(p); err != nil {
		return "", err
	}
	if err := (proto.BrowserSetDownloadBehavior{BrowserContextID: id, Behavior: proto.BrowserSetDownloadBehaviorBehaviorDeny}).Call(p); err != nil {
		return "", err
	}
	target, err := (proto.TargetCreateTarget{URL: "about:blank", BrowserContextID: id}).Call(p)
	if err != nil || target.TargetID == "" {
		return "", errCapture
	}
	attached, err := (proto.TargetAttachToTarget{TargetID: target.TargetID, Flatten: true}).Call(p)
	if err != nil || attached.SessionID == "" {
		return "", errCapture
	}
	p.session = attached.SessionID
	if err := (proto.EmulationSetDeviceMetricsOverride{Width: w, Height: h, DeviceScaleFactor: 1}).Call(p); err != nil {
		return "", err
	}
	if err := (proto.EmulationSetScrollbarsHidden{Hidden: true}).Call(p); err != nil {
		return "", err
	}
	if err := (proto.PageSetInterceptFileChooserDialog{Enabled: true}).Call(p); err != nil {
		return "", err
	}
	tree, err := (proto.PageGetFrameTree{}).Call(p)
	if err != nil || tree.FrameTree == nil || tree.FrameTree.Frame == nil || tree.FrameTree.Frame.ID == "" {
		return "", errCapture
	}
	p.mainFrame = tree.FrameTree.Frame.ID
	return id, nil
}

func (p *pipe) screenshot(address string) ([]byte, error) {
	// CSP denies window.open even though Chrome still emits Page.windowOpen
	// for the attempt. Pause any new related target before it can run and
	// abort the capture if one was actually attached.
	if err := (proto.TargetSetAutoAttach{AutoAttach: true, WaitForDebuggerOnStart: true, Flatten: true}).Call(p); err != nil {
		return nil, err
	}
	if err := (proto.PageEnable{}).Call(p); err != nil {
		return nil, err
	}
	if err := (proto.PageSetLifecycleEventsEnabled{Enabled: true}).Call(p); err != nil {
		return nil, err
	}
	if err := (proto.NetworkSetBypassServiceWorker{Bypass: true}).Call(p); err != nil {
		return nil, err
	}
	if err := (proto.FetchEnable{}).Call(p); err != nil {
		return nil, err
	}
	// Capture always has a 12 s or shorter render context. Reserve the
	// tail for the screenshot, bounded re-encoding and optional icon.
	deadline, _ := p.ctx.Deadline()
	p.captureBy = deadline.Add(-2500 * time.Millisecond)
	nav, err := (proto.PageNavigate{URL: address + "/"}).Call(p)
	if err != nil || nav.FrameID != p.mainFrame || nav.ErrorText != "" {
		return nil, errCapture
	}
	if _, err := p.wait(0); err != nil {
		return nil, err
	}
	p.frozen = true
	// Page.getFrameTree also drains lifecycle events that may have been
	// queued behind a slow response. Accept an incomplete load only if
	// this exact, allowed document has already painted.
	tree, err := (proto.PageGetFrameTree{}).Call(p)
	if err != nil || tree.FrameTree == nil || tree.FrameTree.Frame == nil {
		return nil, errCapture
	}
	frame := tree.FrameTree.Frame
	if !p.document || (!p.loaded && !p.painted) || !p.validFrame(frame) || frame.LoaderID != p.loader {
		return nil, errBlocked
	}
	metrics, err := (proto.PageGetLayoutMetrics{}).Call(p)
	if err != nil || metrics.CSSContentSize == nil || metrics.CSSContentSize.Width > 8192 || metrics.CSSContentSize.Height > 32768 {
		return nil, errLimit
	}
	return p.pixels(false)
}

func (p *pipe) pixels(icon bool) ([]byte, error) {
	screen, err := (proto.PageCaptureScreenshot{Format: proto.PageCaptureScreenshotFormatPng, FromSurface: true}).Call(p)
	if err != nil {
		return nil, errCapture
	}
	return raster(screen.Data, icon)
}
