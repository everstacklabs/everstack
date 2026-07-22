package agents

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/agentproject"
	"github.com/everstacklabs/everstack/internal/cli/client"
	agentsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	functionsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/functions/v1"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/structpb"
)

// projectMetaKey is the agent-config key `evs deploy` uses to stamp the
// deployed project state, enabling drift detection on the next deploy.
const projectMetaKey = "agentproject"

// agentLinkTargetAgent is the AgentLink target_type used when both ends of
// the link are agent definitions.
const agentLinkTargetAgent = "agent"

func newDeployCmd() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:   "deploy [dir]",
		Short: "Deploy an agent project directory to the platform",
		Long: `Deploy a directory-based agent project (agent.yaml, instructions.md,
tools/, skills/, subagents/) to the platform.

Deploy is an idempotent upsert keyed by the agent name: tools/* files become
sandboxed platform functions, skills become inline skills, triggers are
synced, and the agent shows up in the dashboard like any other. If the agent
was edited in the dashboard since the last deploy, deploy refuses to
overwrite it; reconcile with ` + "`evs agents pull`" + ` or pass --force.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir := "."
			if len(args) == 1 {
				dir = args[0]
			}
			return runDeploy(cmd, dir, force)
		},
	}
	cmd.Flags().BoolVar(&force, "force", false, "overwrite even if the agent changed in the dashboard since the last deploy")
	return cmd
}

func runDeploy(cmd *cobra.Command, dir string, force bool) error {
	out := cmd.OutOrStdout()
	ctx := cmd.Context()

	p, err := agentproject.Load(dir)
	if err != nil {
		return err
	}
	f, err := requireFactory()
	if err != nil {
		return err
	}

	agent, err := deployProject(ctx, f, out, p, agentsv1.AgentMode_AGENT_MODE_PRIMARY, force)
	if err != nil {
		return err
	}

	// Triggers declared in agent.yaml (create or update by name; triggers
	// that exist only on the platform are reported, never deleted).
	if err := syncTriggers(ctx, f, cmd, agent.GetId(), p); err != nil {
		return err
	}

	// Subagents deploy as their own definitions in subagent mode and are
	// linked back to the parent as subordinates.
	for _, sub := range p.Subagents {
		subAgent, err := deployProject(ctx, f, out, sub, agentsv1.AgentMode_AGENT_MODE_SUBAGENT, force)
		if err != nil {
			return fmt.Errorf("subagent %s: %w", sub.Config.Name, err)
		}
		if err := syncTriggers(ctx, f, cmd, subAgent.GetId(), sub); err != nil {
			return fmt.Errorf("subagent %s: %w", sub.Config.Name, err)
		}
		if err := linkSubagent(ctx, f, out, agent.GetId(), subAgent); err != nil {
			return fmt.Errorf("subagent %s: %w", sub.Config.Name, err)
		}
	}

	if len(p.Config.Channels) > 0 {
		fmt.Fprintln(out, "  channels: not synced by the CLI beta yet; bind channels in the dashboard (Deployments > Channels)")
	}

	fmt.Fprintf(out, "\nDeployed %s. Try it:\n  evs agents run %s \"hello\"\n", p.Config.Name, p.Config.Name)
	return nil
}

// deployProject upserts one project as a single agent definition together
// with its tool functions. Subagents reuse it, so a nested project gets the
// same drift protection and deploy stamp as a root one.
func deployProject(
	ctx context.Context,
	f *client.Factory,
	out io.Writer,
	p *agentproject.Project,
	mode agentsv1.AgentMode,
	force bool,
) (*agentsv1.AgentDefinition, error) {
	// 1. Upsert each local tool file as an isolated platform function.
	toolNames := append([]string(nil), p.BuiltinTools...)
	for _, tf := range p.ToolFiles {
		if err := upsertFunction(ctx, f, &tf); err != nil {
			return nil, fmt.Errorf("tool %s: %w", tf.Name, err)
		}
		toolNames = append(toolNames, tf.Name)
		fmt.Fprintf(out, "  tool %-24s -> functions runtime (%s)\n", tf.Name, tf.Runtime)
	}

	// 2. Resolve the target agent and check for dashboard drift.
	existing, err := findAgentByName(ctx, f, p.Config.Name)
	if err != nil {
		return nil, err
	}
	if existing != nil && !force {
		if err := checkDrift(existing, p.Config.Name); err != nil {
			return nil, err
		}
	}

	// 3. Compile config: user config + inline skills + deploy stamp.
	cfgMap := map[string]any{}
	for k, v := range p.Config.Config {
		cfgMap[k] = v
	}
	if len(p.Skills) > 0 {
		skills := make([]any, 0, len(p.Skills))
		for _, s := range p.Skills {
			skills = append(skills, map[string]any{
				"name":        s.Name,
				"description": s.Description,
				"content":     s.Content,
				"source":      "local",
			})
		}
		cfgMap["skills"] = skills
	}
	cfgMap[projectMetaKey] = map[string]any{
		"hash":        p.Hash(),
		"deployed_at": time.Now().UTC().Format(time.RFC3339),
		"source":      "evs deploy",
	}
	cfgStruct, err := structpb.NewStruct(cfgMap)
	if err != nil {
		return nil, fmt.Errorf("agent config is not JSON-compatible: %w", err)
	}

	// 4. Create or update the agent definition.
	label := "agent"
	if mode == agentsv1.AgentMode_AGENT_MODE_SUBAGENT {
		label = "subagent"
	}
	var agent *agentsv1.AgentDefinition
	if existing == nil {
		req := &agentsv1.CreateAgentRequest{
			Name:               p.Config.Name,
			Model:              p.Config.Model,
			SystemPrompt:       &p.Instructions,
			Tools:              toolNames,
			Config:             cfgStruct,
			Mode:               mode,
			TaskPermissionMode: taskModeToProto(p.Config.Permissions.TaskMode),
		}
		if p.Config.Description != "" {
			req.Description = &p.Config.Description
		}
		applyLimitsCreate(req, p.Config.Limits)
		resp, err := f.Agents().CreateAgent(ctx, connect.NewRequest(req))
		if err != nil {
			return nil, client.MapError(err)
		}
		agent = resp.Msg.GetAgent()
		fmt.Fprintf(out, "  %s %-*s -> created (%s)\n", label, 29-len(label), p.Config.Name, agent.GetId())
	} else {
		req := &agentsv1.UpdateAgentRequest{
			Id:           existing.GetId(),
			Model:        &p.Config.Model,
			SystemPrompt: &p.Instructions,
			Tools:        toolNames,
			Config:       cfgStruct,
			Mode:         &mode,
		}
		if p.Config.Description != "" {
			req.Description = &p.Config.Description
		}
		if tm := taskModeToProto(p.Config.Permissions.TaskMode); tm != agentsv1.TaskPermissionMode_TASK_PERMISSION_MODE_UNSPECIFIED {
			req.TaskPermissionMode = &tm
		}
		applyLimitsUpdate(req, p.Config.Limits)
		resp, err := f.Agents().UpdateAgent(ctx, connect.NewRequest(req))
		if err != nil {
			return nil, client.MapError(err)
		}
		agent = resp.Msg.GetAgent()
		fmt.Fprintf(out, "  %s %-*s -> updated (%s)\n", label, 29-len(label), p.Config.Name, agent.GetId())
	}

	return agent, nil
}

// linkSubagent attaches a deployed subagent to its parent as a subordinate.
// Links are matched on target id, so re-deploying an unchanged project does
// not accumulate duplicates.
func linkSubagent(
	ctx context.Context,
	f *client.Factory,
	out io.Writer,
	parentID string,
	sub *agentsv1.AgentDefinition,
) error {
	resp, err := f.Agents().ListAgentLinks(ctx, connect.NewRequest(&agentsv1.ListAgentLinksRequest{AgentId: parentID}))
	if err != nil {
		return client.MapError(err)
	}
	for _, link := range resp.Msg.GetLinks() {
		if link.GetTargetId() == sub.GetId() &&
			link.GetLinkType() == agentsv1.AgentLinkType_AGENT_LINK_TYPE_SUBORDINATE {
			return nil
		}
	}

	name := sub.GetName()
	if _, err := f.Agents().CreateAgentLink(ctx, connect.NewRequest(&agentsv1.CreateAgentLinkRequest{
		SourceAgentId: parentID,
		TargetType:    agentLinkTargetAgent,
		TargetId:      sub.GetId(),
		TargetName:    &name,
		LinkType:      agentsv1.AgentLinkType_AGENT_LINK_TYPE_SUBORDINATE,
		Protocol:      agentsv1.AgentLinkProtocol_AGENT_LINK_PROTOCOL_INTERNAL,
	})); err != nil {
		return client.MapError(err)
	}
	fmt.Fprintf(out, "  link %-24s -> subordinate of parent\n", name)
	return nil
}

// checkDrift refuses to overwrite dashboard edits made since the last
// `evs deploy` stamp. A missing stamp on an existing agent means the name
// collides with an agent this project does not manage.
func checkDrift(existing *agentsv1.AgentDefinition, name string) error {
	meta := existing.GetConfig().GetFields()[projectMetaKey]
	if meta == nil {
		return fmt.Errorf("an agent named %q already exists but was not created by `evs deploy`; pass --force to take it over, or rename this project", name)
	}
	deployedAtRaw := meta.GetStructValue().GetFields()["deployed_at"].GetStringValue()
	deployedAt, err := time.Parse(time.RFC3339, deployedAtRaw)
	if err != nil {
		return nil // unreadable stamp: do not block
	}
	// Small grace window: the update that wrote the stamp itself bumps
	// updated_at fractionally after the stamp time.
	if existing.GetUpdatedAt().AsTime().After(deployedAt.Add(5 * time.Second)) {
		return fmt.Errorf("agent %q was modified in the dashboard after the last deploy (%s); run `evs agents pull %s` to reconcile, or pass --force to overwrite", name, existing.GetUpdatedAt().AsTime().Format(time.RFC3339), name)
	}
	return nil
}

func upsertFunction(ctx context.Context, f *client.Factory, tf *agentproject.ToolFile) error {
	iso := &functionsv1.IsolatedConfig{Runtime: tf.Runtime, Code: tf.Code}
	var params *structpb.Struct
	if tf.Parameters != nil {
		s, err := structpb.NewStruct(tf.Parameters)
		if err != nil {
			return fmt.Errorf("params sidecar is not JSON-compatible: %w", err)
		}
		params = s
	}

	existing, err := f.Functions().GetFunctionByName(ctx, connect.NewRequest(&functionsv1.GetFunctionByNameRequest{Name: tf.Name}))
	if err != nil {
		var cerr *connect.Error
		if !errors.As(err, &cerr) || cerr.Code() != connect.CodeNotFound {
			return client.MapError(err)
		}
		_, err = f.Functions().CreateFunction(ctx, connect.NewRequest(&functionsv1.CreateFunctionRequest{
			Name:       tf.Name,
			Mode:       functionsv1.ExecutionMode_EXECUTION_MODE_ISOLATED,
			Isolated:   iso,
			Parameters: params,
		}))
		return client.MapError(err)
	}

	mode := functionsv1.ExecutionMode_EXECUTION_MODE_ISOLATED
	_, err = f.Functions().UpdateFunction(ctx, connect.NewRequest(&functionsv1.UpdateFunctionRequest{
		Id:         existing.Msg.GetFunction().GetId(),
		Mode:       &mode,
		Isolated:   iso,
		Parameters: params,
	}))
	return client.MapError(err)
}

func syncTriggers(ctx context.Context, f *client.Factory, cmd *cobra.Command, agentID string, p *agentproject.Project) error {
	out := cmd.OutOrStdout()
	if len(p.Config.Triggers) == 0 {
		return nil
	}

	listResp, err := f.Agents().ListAgentTriggers(ctx, connect.NewRequest(&agentsv1.ListAgentTriggersRequest{AgentId: agentID}))
	if err != nil {
		return client.MapError(err)
	}
	byName := map[string]*agentsv1.AgentTrigger{}
	for _, t := range listResp.Msg.GetTriggers() {
		byName[t.GetName()] = t
	}
	declared := map[string]struct{}{}

	for i, t := range p.Config.Triggers {
		name := t.Name
		if name == "" {
			name = fmt.Sprintf("%s-%s-%d", p.Config.Name, t.Type, i+1)
		}
		declared[name] = struct{}{}

		if existing := byName[name]; existing != nil {
			_, err := f.Agents().UpdateAgentTrigger(ctx, connect.NewRequest(&agentsv1.UpdateAgentTriggerRequest{
				Id:             existing.GetId(),
				Name:           name,
				Enabled:        true,
				CronExpression: t.Schedule,
				CronTimezone:   t.Timezone,
				EventType:      t.Event,
				InputTemplate:  t.Input,
			}))
			if err != nil {
				return fmt.Errorf("trigger %s: %w", name, client.MapError(err))
			}
			fmt.Fprintf(out, "  trigger %-21s -> updated (%s)\n", name, t.Type)
			continue
		}

		resp, err := f.Agents().CreateAgentTrigger(ctx, connect.NewRequest(&agentsv1.CreateAgentTriggerRequest{
			AgentId:        agentID,
			Name:           name,
			TriggerType:    t.Type,
			CronExpression: t.Schedule,
			CronTimezone:   t.Timezone,
			EventType:      t.Event,
			InputTemplate:  t.Input,
		}))
		if err != nil {
			return fmt.Errorf("trigger %s: %w", name, client.MapError(err))
		}
		fmt.Fprintf(out, "  trigger %-21s -> created (%s)\n", name, t.Type)
		if url := resp.Msg.GetWebhookUrl(); url != "" {
			fmt.Fprintf(out, "    webhook URL:    %s\n", url)
		}
		if secret := resp.Msg.GetWebhookSecret(); secret != "" {
			fmt.Fprintf(out, "    webhook secret: %s (shown once)\n", secret)
		}
	}

	for name := range byName {
		if _, ok := declared[name]; !ok {
			fmt.Fprintf(out, "  trigger %-21s -> exists on the platform but not in agent.yaml (left untouched)\n", name)
		}
	}
	return nil
}

func applyLimitsCreate(req *agentsv1.CreateAgentRequest, l agentproject.Limits) {
	if l.MaxTurns > 0 {
		v := int32(l.MaxTurns)
		req.MaxTurns = &v
	}
	if l.MaxToolCallsPerTurn > 0 {
		v := int32(l.MaxToolCallsPerTurn)
		req.MaxToolCallsPerTurn = &v
	}
	if l.MaxSteps > 0 {
		v := int32(l.MaxSteps)
		req.MaxSteps = &v
	}
}

func applyLimitsUpdate(req *agentsv1.UpdateAgentRequest, l agentproject.Limits) {
	if l.MaxTurns > 0 {
		v := int32(l.MaxTurns)
		req.MaxTurns = &v
	}
	if l.MaxToolCallsPerTurn > 0 {
		v := int32(l.MaxToolCallsPerTurn)
		req.MaxToolCallsPerTurn = &v
	}
	if l.MaxSteps > 0 {
		v := int32(l.MaxSteps)
		req.MaxSteps = &v
	}
}
