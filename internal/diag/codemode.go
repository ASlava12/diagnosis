package diag

import (
	"context"

	"github.com/ASlava12/diagnosis/internal/codemode"
)

// CodeMode parses and runs a minimal safe diagnostic DSL.
func (s *Service) CodeMode(ctx context.Context, args map[string]any) (any, error) {
	program, err := codemode.ProgramFromArgs(args)
	if err != nil {
		return nil, err
	}
	return s.CodeModeExecutor().Execute(ctx, *program)
}

// CodeModeExecutor returns an executor bounded by service configuration.
func (s *Service) CodeModeExecutor() *codemode.Executor {
	limits := codemode.Limits{MaxSteps: s.Limits.MaxSteps, MaxIterations: s.Limits.MaxIterations, MaxResultItems: s.Limits.MaxResultItems, MaxDepth: s.Limits.MaxDepth}
	return codemode.New(metricCaller{s}, limits)
}
