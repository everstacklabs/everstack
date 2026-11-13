package tools

import (
	"context"
	"encoding/json"
	"errors"

	functioninvoker "github.com/everstacklabs/everstack/internal/functions/invoker"
	functionsquery "github.com/everstacklabs/everstack/internal/query/handlers/functions"
	"github.com/google/uuid"
)

type FunctionAdapter struct {
	invoker *functioninvoker.Invoker
}

func NewFunctionAdapter(invoker *functioninvoker.Invoker) (*FunctionAdapter, error) {
	if invoker == nil {
		return nil, errors.New("function invoker is required")
	}
	return &FunctionAdapter{invoker: invoker}, nil
}

func (a *FunctionAdapter) function(ctx context.Context, owner Owner, id, name string) (*functionsquery.FunctionReadModel, error) {
	if owner.InstanceID == "" {
		return nil, ErrDenied
	}
	fn, err := a.invoker.Lookup(ctx, functioninvoker.Request{
		TenantID:     owner.InstanceID,
		FunctionID:   id,
		FunctionName: name,
		Source:       functioninvoker.SourceAgent,
	})
	if errors.Is(err, functioninvoker.ErrFunctionNotFound) ||
		errors.Is(err, functioninvoker.ErrFunctionDisabled) ||
		errors.Is(err, functioninvoker.ErrTenantRequired) {
		return nil, ErrDenied
	}
	return fn, err
}

func (a *FunctionAdapter) ResolveFunction(ctx context.Context, owner Owner, id, name string) (Grant, error) {
	fn, err := a.function(ctx, owner, id, name)
	if err != nil {
		return Grant{}, err
	}
	params := map[string]any{}
	if len(fn.Parameters) > 0 && json.Unmarshal(fn.Parameters, &params) != nil {
		return Grant{}, errors.New("invalid function parameter schema")
	}
	description := ""
	if fn.Description.Valid {
		description = fn.Description.String
	}
	return Grant{Kind: "function", ResourceID: fn.ID, Name: fn.Name, Description: description, Parameters: params}, nil
}

func (a *FunctionAdapter) ExecuteFunction(ctx context.Context, owner Owner, grant Grant, args map[string]any) (any, error) {
	if owner.InstanceID == "" {
		return nil, ErrDenied
	}
	result, err := a.invoker.Invoke(ctx, functioninvoker.Request{
		TenantID:     owner.InstanceID,
		UserID:       owner.PrincipalID,
		FunctionID:   grant.ResourceID,
		FunctionName: grant.Name,
		Arguments:    args,
		Source:       functioninvoker.SourceAgent,
		RequestID:    uuid.NewString(),
		ToolCallID:   uuid.NewString(),
	})
	if err != nil {
		return nil, err
	}
	if result == nil || result.ToolResult == nil || !result.ToolResult.Success {
		return nil, errors.New("function execution failed")
	}
	return result.ToolResult.Content, nil
}
