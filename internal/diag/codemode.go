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
	if limits.MaxSteps <= 0 {
		limits.MaxSteps = 50
	}
	if limits.MaxIterations <= 0 {
		limits.MaxIterations = 2000
	}
	if limits.MaxResultItems <= 0 {
		limits.MaxResultItems = 1000
	}
	if limits.MaxDepth <= 0 {
		limits.MaxDepth = 30
	}
	return codemode.New(s, limits)
}
