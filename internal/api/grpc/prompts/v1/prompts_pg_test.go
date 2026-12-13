package v1

import (
	"context"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/everstacklabs/everstack/internal/commands"
	cmd "github.com/everstacklabs/everstack/internal/commands/handlers/prompts"
	"github.com/everstacklabs/everstack/internal/cqrs"
	"github.com/everstacklabs/everstack/internal/database"
	"github.com/everstacklabs/everstack/internal/database/migrations/migratedpg"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/query"
	queries "github.com/everstacklabs/everstack/internal/query/handlers/prompts"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/prompts/v1"
)

func TestPGPromptPublishing(t *testing.T) {
	db := migratedpg.New(t, "prompt_publishing")
	const tenant = "org-a"
	ctx, cancel := context.WithTimeout(contextkeys.WithTenantID(context.Background(), tenant), 30*time.Second)
	defer cancel()
	ctx = contextkeys.WithUserID(ctx, "creator")
	events := database.NewInMemoryEventBus()
	projections := database.NewProjectionManager(db, events)
	if err := projections.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	cb := commands.NewCommandBus(nil, events)
	cb.RegisterHandler(cmd.NewPromptsCommandHandler())
	qb := query.NewQueryBus()
	qb.RegisterHandler(queries.NewGetPromptQueryHandler(db))
	qb.RegisterHandler(queries.NewListPromptsQueryHandler(db))
	qb.RegisterHandler(queries.NewGetPromptVersionQueryHandler(db))
	qb.RegisterHandler(queries.NewListPromptVersionsQueryHandler(db))
	sys := &cqrs.System{CommandBus: cb, QueryBus: qb, ProjectionManager: projections}
	ctx = cqrs.WithSystem(ctx, sys)
	s := &PromptServer{ctx: ctx, db: db}
	foreign := contextkeys.WithTenantID(ctx, "org-b")
	messages := []*pb.PromptMessage{{Role: "user", Content: "{{input}}"}}
	config, _ := structpb.NewStruct(map[string]any{"model": "sample", "temperature": 0.0})
	create := connect.NewRequest(&pb.CreatePromptRequest{Name: "Summarize", Tags: []string{"beta"}, Messages: messages, Config: config})
	res, err := s.CreatePrompt(ctx, create)
	if err != nil {
		t.Fatal(err)
	}
	id := res.Msg.Prompt.Id
	if _, err := s.CreatePrompt(ctx, create); connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Fatalf("duplicate: %v", err)
	}
	if _, err := s.CreatePrompt(foreign, create); err != nil {
		t.Fatal(err)
	}
	first, err := s.GetPromptVersion(ctx, connect.NewRequest(&pb.GetPromptVersionRequest{PromptId: id}))
	if err != nil || first.Msg.Version.Version != 1 || !proto.Equal(config, first.Msg.Version.Config) {
		t.Fatalf("initial version: %v %v", first, err)
	}
	if _, err := s.GetPromptVersion(foreign, connect.NewRequest(&pb.GetPromptVersionRequest{PromptId: id})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("foreign version read: %v", err)
	}
	update := connect.NewRequest(&pb.UpdatePromptRequest{Id: id, SetTags: true, Name: proto.String("Summary")})
	if _, err := s.UpdatePrompt(foreign, update); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("foreign update: %v", err)
	}
	updated, err := s.UpdatePrompt(ctx, update)
	if err != nil || updated.Msg.Prompt.Name != "Summary" || len(updated.Msg.Prompt.Tags) != 0 || updated.Msg.Prompt.VersionCount != 1 {
		t.Fatalf("update: %v %v", updated, err)
	}
	labels := func(version int32, names ...string) error {
		_, err := s.SetPromptLabels(ctx, connect.NewRequest(&pb.SetPromptLabelsRequest{PromptId: id, Version: version, Labels: names}))
		return err
	}
	if err := labels(1, "test", "live"); err != nil {
		t.Fatal(err)
	}
	second, err := s.CreatePromptVersion(ctx, connect.NewRequest(&pb.CreatePromptVersionRequest{PromptId: id, Messages: messages, Labels: []string{"live"}}))
	if err != nil || second.Msg.Version.Version != 2 {
		t.Fatalf("new version: %v %v", second, err)
	}
	check := func(version int32, tag string) {
		t.Helper()
		found, err := s.GetPrompt(ctx, connect.NewRequest(&pb.GetPromptRequest{Id: id}))
		if err != nil || found.Msg.Prompt.Labels[tag] != version {
			t.Fatalf("label %s: %v %v", tag, found, err)
		}
		var count int
		if err := db.GetContext(ctx, &count, `SELECT count(*) FROM prompt_versions WHERE prompt_id=$1 AND labels ? $2`, id, tag); err != nil || count != 1 {
			t.Fatalf("label %s has %d owners: %v", tag, count, err)
		}
	}
	check(1, "test")
	check(2, "live")
	// A failed move cannot strip a working label from an existing version.
	if err := writePrompt(ctx, sys, cmd.NewSetPromptLabelsCommand(id, tenant, "creator", "", 999, []string{"live"})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("missing target: %v", err)
	}
	check(2, "live")
	if err := writePrompt(ctx, sys, cmd.NewCreatePromptVersionCommand(id, "org-b", "user", "", 3, messagesFromProto(messages), nil, "", nil)); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("foreign write: %v", err)
	}
	stale := cmd.NewCreatePromptVersionCommand(id, tenant, "creator", "", 2, messagesFromProto(messages), nil, "", []string{"test"})
	if err := writePrompt(ctx, sys, stale); connect.CodeOf(err) != connect.CodeAborted {
		t.Fatalf("stale version: %v", err)
	}
	check(1, "test")
	// Concurrent releases can commit in either order but cannot split a label.
	var wg sync.WaitGroup
	for _, version := range []int32{1, 2} {
		wg.Add(1)
		go func(v int32) {
			defer wg.Done()
			if err := labels(v, "release"); err != nil {
				t.Error(err)
			}
		}(version)
	}
	wg.Wait()
	summary, err := s.GetPrompt(ctx, connect.NewRequest(&pb.GetPromptRequest{Id: id}))
	if err != nil {
		t.Fatal(err)
	}
	check(summary.Msg.Prompt.Labels["release"], "release")
	// An insert failure for v1 must leave no empty shell behind.
	bad := cmd.NewCreatePromptCommand(tenant, "Failed", "", "creator", "", nil, messagesFromProto(messages), nil, "")
	bad.VersionID = first.Msg.Version.Id
	if err := cb.Dispatch(ctx, bad); err == nil {
		t.Fatal("accepted duplicate version id")
	}
	if _, err := s.GetPrompt(ctx, connect.NewRequest(&pb.GetPromptRequest{Id: bad.ID})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("prompt shell leaked: %v", err)
	}
	if _, err := s.DeletePrompt(ctx, connect.NewRequest(&pb.DeletePromptRequest{Id: id})); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreatePromptVersion(ctx, connect.NewRequest(&pb.CreatePromptVersionRequest{PromptId: id, Messages: messages})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("modified archived prompt: %v", err)
	}
	if _, err := s.GetPromptVersion(ctx, connect.NewRequest(&pb.GetPromptVersionRequest{PromptId: id, Version: proto.Int32(1)})); err != nil {
		t.Fatalf("lost historical v1: %v", err)
	}
}
