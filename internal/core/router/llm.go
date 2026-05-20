package router

import (
	"context"
	"encoding/json"
	"fmt"

	"odin-os/internal/executors/contract"
)

type ExecutorResolver interface {
	Resolve(modelKey string) (contract.Executor, bool)
}

func NewLLMProvider(config Config, resolver ExecutorResolver) func(context.Context, Prompt) (LLMResponse, error) {
	return func(ctx context.Context, prompt Prompt) (LLMResponse, error) {
		if resolver == nil {
			return errorResponse("no executor resolver available"), nil
		}
		executor, ok := resolver.Resolve(config.ModelKey)
		if !ok {
			return errorResponse(fmt.Sprintf("model %q not found in executor resolver", config.ModelKey)), nil
		}

		spec := contract.TaskSpec{
			ID:     "skill-router-match",
			Kind:   contract.TaskKindGeneral,
			Scope:  "repo",
			Prompt: fmt.Sprintf("System: %s\n\nUser: %s", prompt.System, prompt.User),
			Budget: contract.BudgetHints{
				MaxInputTokens:  4000,
				MaxOutputTokens: 500,
			},
			Requirements: contract.Requirements{
				AllowedClasses: []contract.ExecutorClass{contract.ExecutorClassAPI, contract.ExecutorClassBroker},
			},
			Metadata: map[string]string{
				"model_key":         config.ModelKey,
				"provider_model_id": config.ProviderModelID,
			},
		}

		var result contract.ExecutionResult
		var err error
		for attempt := 0; attempt <= config.MaxRetries; attempt++ {
			result, err = executor.RunTask(ctx, spec)
			if err == nil {
				break
			}
			if attempt < config.MaxRetries {
				spec.ID = fmt.Sprintf("skill-router-match-retry-%d", attempt+1)
			}
		}
		if err != nil {
			return errorResponse(fmt.Sprintf("executor error: %v", err)), nil
		}

		return LLMResponse{Body: []byte(result.Output)}, nil
	}
}

func errorResponse(reason string) LLMResponse {
	b, _ := json.Marshal(map[string]any{
		"skill_key":  "",
		"confidence": 0.0,
		"reasoning":  reason,
	})
	return LLMResponse{Body: b}
}
