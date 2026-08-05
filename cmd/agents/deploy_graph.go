package agents

import (
	"context"
	"errors"
	"fmt"
	"io"
	"reflect"
	"sort"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/agentproject"
	"github.com/everstacklabs/everstack/internal/cli/client"
	agentsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	functionsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/functions/v1"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/structpb"
)

const (
	deploymentStampFormat  = 2
	projectionWaitTimeout  = 15 * time.Second
	projectionPollInterval = 100 * time.Millisecond
)

type projectDeployPlan struct {
	project                 *agentproject.Project
	mode                    agentsv1.AgentMode
	existing                *agentsv1.AgentDefinition
	functions               map[string]*functionsv1.Function
	triggers                map[string][]*agentsv1.AgentTrigger
	previousManagedTriggers map[string]string // trigger ID -> last managed name
	managedTriggers         map[string]string // trigger ID -> current managed name
	links                   []*agentsv1.AgentLink
	needsMutation           bool
	agent                   *agentsv1.AgentDefinition
}

type graphDeployPlan struct {
	root     *projectDeployPlan
	projects []*projectDeployPlan
}

// deployGraph performs every remote conflict check before its first write.
// Any mutating deployment removes the old stamp first, converges functions,
// definitions, triggers, and subagent links, then stamps subagents followed by
// the root. A failed partial deployment therefore cannot claim success.
func deployGraph(ctx context.Context, f *client.Factory, out io.Writer, root *agentproject.Project, force bool) error {
	plan, err := preflightDeployGraph(ctx, f, root, force)
	if err != nil {
		return err
	}

	mutating := false
	for _, project := range plan.projects {
		mutating = mutating || project.needsMutation
	}
	if !mutating {
		fmt.Fprintf(out, "  agent %-24s -> already converged\n", root.Config.Name)
		return nil
	}
	// The root stamp is the success marker for the complete graph. Any child
	// mutation must invalidate and later refresh it, even when the root's own
	// definition and links were otherwise unchanged.
	plan.root.needsMutation = true

	// Invalidate existing success stamps before changing any dependent
	// resource. A retry after failure must be explicit with --force.
	for _, project := range plan.projects {
		if project.existing == nil || !project.needsMutation {
			continue
		}
		config, err := desiredAgentConfig(project.project, false)
		if err != nil {
			return err
		}
		if _, err := f.Agents().UpdateAgent(ctx, connect.NewRequest(&agentsv1.UpdateAgentRequest{
			Id:     project.existing.GetId(),
			Config: config,
		})); err != nil {
			return fmt.Errorf("invalidate deployment stamp for %s: %w", project.project.Config.Name, client.MapError(err))
		}
	}

	for _, project := range plan.projects {
		for i := range project.project.ToolFiles {
			tool := &project.project.ToolFiles[i]
			if err := applyFunction(ctx, f, tool, project.project.Config.Name, project.functions[tool.Name], force, out); err != nil {
				return fmt.Errorf("tool %s: %w", tool.Name, err)
			}
		}
	}

	for _, project := range plan.projects {
		if !project.needsMutation {
			project.agent = project.existing
			continue
		}
		config, err := desiredAgentConfig(project.project, false)
		if err != nil {
			return err
		}
		label := "agent"
		if project.mode == agentsv1.AgentMode_AGENT_MODE_SUBAGENT {
			label = "subagent"
		}
		if project.existing == nil {
			resp, err := f.Agents().CreateAgent(ctx, connect.NewRequest(buildCreateAgentRequest(project.project, project.mode, config)))
			if err != nil {
				return fmt.Errorf("create %s %s: %w", label, project.project.Config.Name, client.MapError(err))
			}
			id := resp.Msg.GetAgent().GetId()
			if id == "" {
				return fmt.Errorf("create %s %s returned an empty agent ID", label, project.project.Config.Name)
			}
			project.agent, err = waitForAgentState(ctx, f, id, project.project, project.mode, false)
			if err != nil {
				return fmt.Errorf("create %s %s: %w", label, project.project.Config.Name, err)
			}
			fmt.Fprintf(out, "  %s %-*s -> created (%s)\n", label, 29-len(label), project.project.Config.Name, id)
		} else {
			id := project.existing.GetId()
			_, err := f.Agents().UpdateAgent(ctx, connect.NewRequest(buildUpdateAgentRequest(id, project.project, project.mode, config)))
			if err != nil {
				return fmt.Errorf("update %s %s: %w", label, project.project.Config.Name, client.MapError(err))
			}
			project.agent, err = waitForAgentState(ctx, f, id, project.project, project.mode, false)
			if err != nil {
				return fmt.Errorf("update %s %s: %w", label, project.project.Config.Name, err)
			}
			fmt.Fprintf(out, "  %s %-*s -> updated (%s)\n", label, 29-len(label), project.project.Config.Name, id)
		}
	}

	command := &cobra.Command{}
	command.SetOut(out)
	command.SetErr(out)
	for _, project := range plan.projects {
		if !project.needsMutation {
			continue
		}
		if err := syncTriggers(ctx, f, command, project.agent.GetId(), project.project, project.previousManagedTriggers, force); err != nil {
			return fmt.Errorf("agent %s: %w", project.project.Config.Name, err)
		}
	}

	if plan.root.needsMutation {
		desiredChildren := make([]*agentsv1.AgentDefinition, 0, len(root.Subagents))
		for _, sub := range plan.projects[1:] {
			desiredChildren = append(desiredChildren, sub.agent)
		}
		if err := syncSubagentLinks(ctx, f, out, plan.root.agent.GetId(), desiredChildren, force); err != nil {
			return err
		}
	}
	if err := verifyGraphResources(ctx, f, plan); err != nil {
		return err
	}

	// Stamp children first. The root hash includes child hashes, so the root
	// must be the final success marker for the complete graph.
	for i := len(plan.projects) - 1; i >= 0; i-- {
		project := plan.projects[i]
		if !project.needsMutation {
			continue
		}
		config, err := desiredAgentConfig(project.project, true, project.managedTriggers)
		if err != nil {
			return err
		}
		_, err = f.Agents().UpdateAgent(ctx, connect.NewRequest(buildUpdateAgentRequest(project.agent.GetId(), project.project, project.mode, config)))
		if err != nil {
			return fmt.Errorf("stamp deployment for %s: %w", project.project.Config.Name, client.MapError(err))
		}
		project.agent, err = waitForAgentState(ctx, f, project.agent.GetId(), project.project, project.mode, true)
		if err != nil {
			return fmt.Errorf("stamp deployment for %s: %w", project.project.Config.Name, err)
		}
	}
	return nil
}

func preflightDeployGraph(ctx context.Context, f *client.Factory, root *agentproject.Project, force bool) (*graphDeployPlan, error) {
	plan := &graphDeployPlan{}
	projects := []*agentproject.Project{root}
	projects = append(projects, root.Subagents...)

	for i, project := range projects {
		mode := agentsv1.AgentMode_AGENT_MODE_SUBAGENT
		if i == 0 {
			mode = agentsv1.AgentMode_AGENT_MODE_PRIMARY
		}
		entry := &projectDeployPlan{
			project:                 project,
			mode:                    mode,
			functions:               map[string]*functionsv1.Function{},
			triggers:                map[string][]*agentsv1.AgentTrigger{},
			previousManagedTriggers: map[string]string{},
			managedTriggers:         map[string]string{},
		}
		var err error
		entry.existing, err = findAgentByName(ctx, f, project.Config.Name)
		if err != nil {
			return nil, err
		}

		functionsMatch := true
		for j := range project.ToolFiles {
			tool := &project.ToolFiles[j]
			function, err := lookupFunction(ctx, f, tool.Name)
			if err != nil {
				return nil, fmt.Errorf("tool %s: %w", tool.Name, err)
			}
			entry.functions[tool.Name] = function
			if function == nil || !functionMatchesTool(function, tool) {
				functionsMatch = false
			}
			if err := checkFunctionOwnership(function, tool, project.Config.Name, force); err != nil {
				return nil, fmt.Errorf("agent %s: %w", project.Config.Name, err)
			}
		}

		triggersMatch := entry.existing == nil
		if entry.existing != nil {
			entry.previousManagedTriggers = deploymentStampManagedTriggers(entry.existing)
			resp, err := f.Agents().ListAgentTriggers(ctx, connect.NewRequest(&agentsv1.ListAgentTriggersRequest{AgentId: entry.existing.GetId()}))
			if err != nil {
				return nil, client.MapError(err)
			}
			for _, trigger := range resp.Msg.GetTriggers() {
				entry.triggers[trigger.GetName()] = append(entry.triggers[trigger.GetName()], trigger)
			}
			triggersMatch = declaredTriggersMatch(project, entry.triggers, entry.previousManagedTriggers)

			definitionMatches := agentMatchesProject(entry.existing, project, mode, true)
			if !force {
				if err := checkDrift(entry.existing, project.Config.Name); err != nil {
					return nil, err
				}
				if deploymentStampHash(entry.existing) != project.Hash() || !definitionMatches || !functionsMatch || !triggersMatch {
					return nil, fmt.Errorf("agent %q differs from this project or one of its managed resources; run `evs agents pull %s` to inspect it, or pass --force to converge", project.Config.Name, project.Config.Name)
				}
			}
			entry.needsMutation = !definitionMatches || !functionsMatch || !triggersMatch
		} else {
			entry.needsMutation = true
		}

		plan.projects = append(plan.projects, entry)
		if i == 0 {
			plan.root = entry
		}
	}

	if plan.root.existing != nil {
		resp, err := f.Agents().ListAgentLinks(ctx, connect.NewRequest(&agentsv1.ListAgentLinksRequest{AgentId: plan.root.existing.GetId()}))
		if err != nil {
			return nil, client.MapError(err)
		}
		plan.root.links = resp.Msg.GetLinks()
		linksMatch := subordinateLinksMatch(plan.root.links, plan.projects[1:])
		if !linksMatch && !force {
			return nil, fmt.Errorf("agent %q subordinate links differ from this project; pass --force to converge them", root.Config.Name)
		}
		plan.root.needsMutation = plan.root.needsMutation || !linksMatch
	}
	return plan, nil
}

func verifyGraphResources(ctx context.Context, f *client.Factory, plan *graphDeployPlan) error {
	for _, project := range plan.projects {
		for i := range project.project.ToolFiles {
			tool := &project.project.ToolFiles[i]
			if _, err := waitForFunctionState(ctx, f, tool); err != nil {
				return fmt.Errorf("verify tool %s: %w", tool.Name, err)
			}
		}
		triggerResponse, err := f.Agents().ListAgentTriggers(ctx, connect.NewRequest(&agentsv1.ListAgentTriggersRequest{AgentId: project.agent.GetId()}))
		if err != nil {
			return client.MapError(err)
		}
		remoteTriggers := make(map[string][]*agentsv1.AgentTrigger, len(triggerResponse.Msg.GetTriggers()))
		for _, trigger := range triggerResponse.Msg.GetTriggers() {
			remoteTriggers[trigger.GetName()] = append(remoteTriggers[trigger.GetName()], trigger)
		}
		if !declaredTriggersMatch(project.project, remoteTriggers, project.previousManagedTriggers) {
			return fmt.Errorf("agent %q triggers changed before deployment completed; deployment remains unstamped", project.project.Config.Name)
		}
		project.managedTriggers = map[string]string{}
		for _, desired := range project.project.Config.Triggers {
			actual := remoteTriggers[desired.Name]
			if len(actual) != 1 || actual[0].GetId() == "" {
				return fmt.Errorf("agent %q trigger %q has no stable ID; deployment remains unstamped", project.project.Config.Name, desired.Name)
			}
			project.managedTriggers[actual[0].GetId()] = desired.Name
		}
	}

	linkResponse, err := f.Agents().ListAgentLinks(ctx, connect.NewRequest(&agentsv1.ListAgentLinksRequest{AgentId: plan.root.agent.GetId()}))
	if err != nil {
		return client.MapError(err)
	}
	children := make([]*projectDeployPlan, 0, len(plan.projects)-1)
	for _, project := range plan.projects[1:] {
		children = append(children, &projectDeployPlan{existing: project.agent})
	}
	if !subordinateLinksMatch(linkResponse.Msg.GetLinks(), children) {
		return fmt.Errorf("agent %q subordinate links changed before deployment completed; deployment remains unstamped", plan.root.project.Config.Name)
	}
	return nil
}

func desiredAgentConfig(project *agentproject.Project, stamped bool, managed ...map[string]string) (*structpb.Struct, error) {
	config := make(map[string]any, len(project.Config.Config)+2)
	for key, value := range project.Config.Config {
		config[key] = value
	}
	delete(config, projectMetaKey)
	if len(project.Skills) > 0 {
		skills := make([]any, 0, len(project.Skills))
		for _, skill := range project.Skills {
			skills = append(skills, map[string]any{
				"name":        skill.Name,
				"description": skill.Description,
				"content":     skill.Content,
				"source":      "local",
			})
		}
		config["skills"] = skills
	}
	if stamped {
		var triggerIDs map[string]string
		if len(managed) > 0 {
			triggerIDs = managed[0]
		}
		config[projectMetaKey] = map[string]any{
			"source":           "evs deploy",
			"hash":             project.Hash(),
			"format":           deploymentStampFormat,
			"deployed_at":      time.Now().UTC().Format(time.RFC3339),
			"managed_triggers": managedTriggerManifest(project, triggerIDs),
		}
	}
	result, err := structpb.NewStruct(config)
	if err != nil {
		return nil, fmt.Errorf("agent config is not JSON-compatible: %w", err)
	}
	return result, nil
}

func desiredToolNames(project *agentproject.Project) []string {
	tools := append([]string(nil), project.BuiltinTools...)
	for _, tool := range project.ToolFiles {
		tools = append(tools, tool.Name)
	}
	return tools
}

func buildCreateAgentRequest(project *agentproject.Project, mode agentsv1.AgentMode, config *structpb.Struct) *agentsv1.CreateAgentRequest {
	description := project.Config.Description
	request := &agentsv1.CreateAgentRequest{
		Name:               project.Config.Name,
		Description:        &description,
		Model:              project.Config.Model,
		SystemPrompt:       &project.Instructions,
		Tools:              desiredToolNames(project),
		Config:             config,
		Mode:               mode,
		TaskPermissionMode: taskModeToProto(project.Config.Permissions.TaskMode),
	}
	applyLimitsCreate(request, project.Config.Limits)
	return request
}

func buildUpdateAgentRequest(id string, project *agentproject.Project, mode agentsv1.AgentMode, config *structpb.Struct) *agentsv1.UpdateAgentRequest {
	description := project.Config.Description
	model := project.Config.Model
	prompt := project.Instructions
	maxTurns := int32(project.Config.Limits.MaxTurns)
	maxToolCalls := int32(project.Config.Limits.MaxToolCallsPerTurn)
	maxSteps := int32(project.Config.Limits.MaxSteps)
	taskMode := taskModeToProto(project.Config.Permissions.TaskMode)
	request := &agentsv1.UpdateAgentRequest{
		Id:                  id,
		Description:         &description,
		Model:               &model,
		SystemPrompt:        &prompt,
		Config:              config,
		MaxTurns:            &maxTurns,
		MaxToolCallsPerTurn: &maxToolCalls,
		Mode:                &mode,
		MaxSteps:            &maxSteps,
		TaskPermissionMode:  &taskMode,
	}
	tools := desiredToolNames(project)
	if len(tools) == 0 {
		clear := true
		request.ClearTools = &clear
	} else {
		request.Tools = tools
	}
	return request
}

func agentMatchesProject(agent *agentsv1.AgentDefinition, project *agentproject.Project, mode agentsv1.AgentMode, stamped bool) bool {
	if agent == nil {
		return false
	}
	config, err := desiredAgentConfig(project, stamped)
	if err != nil {
		return false
	}
	return agent.GetName() == project.Config.Name &&
		agent.GetDescription() == project.Config.Description &&
		agent.GetModel() == project.Config.Model &&
		agent.GetSystemPrompt() == project.Instructions &&
		reflect.DeepEqual(agent.GetTools(), desiredToolNames(project)) &&
		reflect.DeepEqual(comparableAgentConfig(agent.GetConfig().AsMap()), comparableAgentConfig(config.AsMap())) &&
		agent.GetMaxTurns() == int32(project.Config.Limits.MaxTurns) &&
		agent.GetMaxToolCallsPerTurn() == int32(project.Config.Limits.MaxToolCallsPerTurn) &&
		agent.GetMaxSteps() == int32(project.Config.Limits.MaxSteps) &&
		agent.GetMode() == mode &&
		agent.GetTaskPermissionMode() == taskModeToProto(project.Config.Permissions.TaskMode)
}

func deploymentStampHash(agent *agentsv1.AgentDefinition) string {
	meta := agent.GetConfig().GetFields()[projectMetaKey].GetStructValue()
	return meta.GetFields()["hash"].GetStringValue()
}

func comparableAgentConfig(config map[string]any) map[string]any {
	result := make(map[string]any, len(config))
	for key, value := range config {
		result[key] = value
	}
	meta, ok := result[projectMetaKey].(map[string]any)
	if !ok {
		return result
	}
	metaCopy := make(map[string]any, len(meta))
	for key, value := range meta {
		switch key {
		case "deployed_at":
			continue
		case "managed_triggers":
			names := []string{}
			if entries, ok := value.([]any); ok {
				for _, entry := range entries {
					if record, ok := entry.(map[string]any); ok {
						if name, ok := record["name"].(string); ok {
							names = append(names, name)
						}
					}
				}
			}
			sort.Strings(names)
			normalized := make([]any, len(names))
			for i, name := range names {
				normalized[i] = name
			}
			metaCopy[key] = normalized
		default:
			metaCopy[key] = value
		}
	}
	result[projectMetaKey] = metaCopy
	return result
}

func managedTriggerManifest(project *agentproject.Project, ids map[string]string) []any {
	entries := make([]map[string]any, 0, len(project.Config.Triggers))
	for _, trigger := range project.Config.Triggers {
		id := ""
		for candidateID, name := range ids {
			if name == trigger.Name {
				id = candidateID
				break
			}
		}
		entries = append(entries, map[string]any{"id": id, "name": trigger.Name})
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i]["name"].(string) < entries[j]["name"].(string)
	})
	result := make([]any, len(entries))
	for i, entry := range entries {
		result[i] = entry
	}
	return result
}

func deploymentStampManagedTriggers(agent *agentsv1.AgentDefinition) map[string]string {
	managed := map[string]string{}
	meta := agent.GetConfig().GetFields()[projectMetaKey].GetStructValue()
	for _, value := range meta.GetFields()["managed_triggers"].GetListValue().GetValues() {
		record := value.GetStructValue()
		id := record.GetFields()["id"].GetStringValue()
		name := record.GetFields()["name"].GetStringValue()
		if id != "" && name != "" {
			managed[id] = name
		}
	}
	return managed
}

func lookupFunction(ctx context.Context, f *client.Factory, name string) (*functionsv1.Function, error) {
	resp, err := f.Functions().GetFunctionByName(ctx, connect.NewRequest(&functionsv1.GetFunctionByNameRequest{Name: name}))
	if err != nil {
		var connectErr *connect.Error
		if errors.As(err, &connectErr) && connectErr.Code() == connect.CodeNotFound {
			return nil, nil
		}
		return nil, client.MapError(err)
	}
	if resp.Msg.GetFunction() == nil {
		return nil, fmt.Errorf("function lookup for %q returned an empty function", name)
	}
	return resp.Msg.GetFunction(), nil
}

func waitForAgentState(
	ctx context.Context,
	f *client.Factory,
	id string,
	project *agentproject.Project,
	mode agentsv1.AgentMode,
	stamped bool,
) (*agentsv1.AgentDefinition, error) {
	waitCtx, cancel := context.WithTimeout(ctx, projectionWaitTimeout)
	defer cancel()
	for {
		resp, err := f.Agents().GetAgent(waitCtx, connect.NewRequest(&agentsv1.GetAgentRequest{Id: id}))
		if err == nil && agentMatchesProject(resp.Msg.GetAgent(), project, mode, stamped) {
			return resp.Msg.GetAgent(), nil
		}
		if err != nil && !connectErrorHasCode(err, connect.CodeNotFound) {
			return nil, client.MapError(err)
		}
		select {
		case <-waitCtx.Done():
			return nil, fmt.Errorf("agent %q did not reach the requested projected state before timeout; deployment remains unstamped", project.Config.Name)
		case <-time.After(projectionPollInterval):
		}
	}
}

func waitForFunctionState(ctx context.Context, f *client.Factory, tool *agentproject.ToolFile) (*functionsv1.Function, error) {
	waitCtx, cancel := context.WithTimeout(ctx, projectionWaitTimeout)
	defer cancel()
	for {
		function, err := lookupFunction(waitCtx, f, tool.Name)
		if err == nil && function != nil && functionMatchesTool(function, tool) {
			return function, nil
		}
		if err != nil {
			return nil, err
		}
		select {
		case <-waitCtx.Done():
			return nil, fmt.Errorf("function %q did not reach the requested projected state before timeout; deployment remains unstamped", tool.Name)
		case <-time.After(projectionPollInterval):
		}
	}
}

func connectErrorHasCode(err error, code connect.Code) bool {
	var connectErr *connect.Error
	return errors.As(err, &connectErr) && connectErr.Code() == code
}

func applyFunction(ctx context.Context, f *client.Factory, tool *agentproject.ToolFile, agentName string, existing *functionsv1.Function, force bool, out io.Writer) error {
	if existing != nil && functionMatchesTool(existing, tool) {
		fmt.Fprintf(out, "  tool %-24s -> already converged (%s)\n", tool.Name, tool.Runtime)
		return nil
	}
	if err := checkFunctionOwnership(existing, tool, agentName, force); err != nil {
		return err
	}
	parameters, err := structpb.NewStruct(tool.Parameters)
	if err != nil {
		return fmt.Errorf("params sidecar is not JSON-compatible: %w", err)
	}
	isolated := &functionsv1.IsolatedConfig{Runtime: tool.Runtime, Code: tool.Code}
	if existing != nil && existing.GetIsolated() != nil {
		isolated.Packages = append([]string(nil), existing.GetIsolated().GetPackages()...)
		isolated.DockerHost = existing.GetIsolated().GetDockerHost()
	}
	description := managedFunctionDescription(agentName)
	if existing == nil {
		_, err := f.Functions().CreateFunction(ctx, connect.NewRequest(&functionsv1.CreateFunctionRequest{
			Name:        tool.Name,
			Description: &description,
			Mode:        functionsv1.ExecutionMode_EXECUTION_MODE_ISOLATED,
			Isolated:    isolated,
			Parameters:  parameters,
		}))
		if err != nil {
			return client.MapError(err)
		}
		if _, err := waitForFunctionState(ctx, f, tool); err != nil {
			return err
		}
		fmt.Fprintf(out, "  tool %-24s -> created (%s)\n", tool.Name, tool.Runtime)
		return nil
	}
	mode := functionsv1.ExecutionMode_EXECUTION_MODE_ISOLATED
	enabled := true
	_, err = f.Functions().UpdateFunction(ctx, connect.NewRequest(&functionsv1.UpdateFunctionRequest{
		Id:          existing.GetId(),
		Description: &description,
		Mode:        &mode,
		Isolated:    isolated,
		Parameters:  parameters,
		Enabled:     &enabled,
	}))
	if err != nil {
		return client.MapError(err)
	}
	if _, err := waitForFunctionState(ctx, f, tool); err != nil {
		return err
	}
	fmt.Fprintf(out, "  tool %-24s -> updated (%s)\n", tool.Name, tool.Runtime)
	return nil
}

func declaredTriggersMatch(
	project *agentproject.Project,
	remote map[string][]*agentsv1.AgentTrigger,
	previousManaged map[string]string,
) bool {
	declared := make(map[string]struct{}, len(project.Config.Triggers))
	remoteByID := map[string]*agentsv1.AgentTrigger{}
	for _, triggers := range remote {
		for _, trigger := range triggers {
			remoteByID[trigger.GetId()] = trigger
		}
	}
	for _, desired := range project.Config.Triggers {
		declared[desired.Name] = struct{}{}
		actual := remote[desired.Name]
		if len(actual) != 1 || !triggerMatches(actual[0], desired) {
			return false
		}
	}
	for id, name := range previousManaged {
		actual := remoteByID[id]
		if actual != nil && actual.GetName() != name {
			return false
		}
		if _, stillDeclared := declared[name]; !stillDeclared && actual != nil {
			return false
		}
	}
	return true
}

func triggerMatches(actual *agentsv1.AgentTrigger, desired agentproject.Trigger) bool {
	return actual != nil &&
		actual.GetName() == desired.Name &&
		actual.GetEnabled() == desired.IsEnabled() &&
		actual.GetTriggerType() == desired.Type &&
		actual.GetCronExpression() == desired.Schedule &&
		actual.GetCronTimezone() == desired.Timezone &&
		actual.GetEventSourceAgentId() == desired.SourceAgentID &&
		actual.GetEventType() == desired.Event &&
		actual.GetInputTemplate() == desired.Input
}

func subordinateLinksMatch(links []*agentsv1.AgentLink, children []*projectDeployPlan) bool {
	desired := make(map[string]struct{}, len(children))
	for _, child := range children {
		if child.existing == nil {
			return false
		}
		desired[child.existing.GetId()] = struct{}{}
	}
	seen := map[string]struct{}{}
	for _, link := range links {
		if link.GetLinkType() != agentsv1.AgentLinkType_AGENT_LINK_TYPE_SUBORDINATE || link.GetTargetType() != agentLinkTargetAgent {
			continue
		}
		if _, ok := desired[link.GetTargetId()]; !ok {
			return false
		}
		if _, duplicate := seen[link.GetTargetId()]; duplicate {
			return false
		}
		seen[link.GetTargetId()] = struct{}{}
	}
	return len(seen) == len(desired)
}

func syncSubagentLinks(ctx context.Context, f *client.Factory, out io.Writer, parentID string, children []*agentsv1.AgentDefinition, force bool) error {
	resp, err := f.Agents().ListAgentLinks(ctx, connect.NewRequest(&agentsv1.ListAgentLinksRequest{AgentId: parentID}))
	if err != nil {
		return client.MapError(err)
	}
	desired := make(map[string]*agentsv1.AgentDefinition, len(children))
	for _, child := range children {
		desired[child.GetId()] = child
	}
	seen := map[string]struct{}{}
	for _, link := range resp.Msg.GetLinks() {
		if link.GetLinkType() != agentsv1.AgentLinkType_AGENT_LINK_TYPE_SUBORDINATE || link.GetTargetType() != agentLinkTargetAgent {
			continue
		}
		_, wanted := desired[link.GetTargetId()]
		_, duplicate := seen[link.GetTargetId()]
		if wanted && !duplicate {
			seen[link.GetTargetId()] = struct{}{}
			continue
		}
		if !force {
			return fmt.Errorf("subordinate links changed during deployment; retry with --force")
		}
		if _, err := f.Agents().DeleteAgentLink(ctx, connect.NewRequest(&agentsv1.DeleteAgentLinkRequest{LinkId: link.GetId()})); err != nil {
			return client.MapError(err)
		}
		fmt.Fprintf(out, "  link %-24s -> removed stale subordinate\n", link.GetTargetName())
	}
	for id, child := range desired {
		if _, ok := seen[id]; ok {
			continue
		}
		name := child.GetName()
		if _, err := f.Agents().CreateAgentLink(ctx, connect.NewRequest(&agentsv1.CreateAgentLinkRequest{
			SourceAgentId: parentID,
			TargetType:    agentLinkTargetAgent,
			TargetId:      id,
			TargetName:    &name,
			LinkType:      agentsv1.AgentLinkType_AGENT_LINK_TYPE_SUBORDINATE,
			Protocol:      agentsv1.AgentLinkProtocol_AGENT_LINK_PROTOCOL_INTERNAL,
		})); err != nil {
			return client.MapError(err)
		}
		fmt.Fprintf(out, "  link %-24s -> subordinate of parent\n", name)
	}
	return nil
}
