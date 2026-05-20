package router

import (
	"context"
	"testing"

	"odin-os/internal/executors/contract"
)

type mockExecutor struct {
	output string
	err    error
}

func (m *mockExecutor) Key() string   { return "mock" }
func (m *mockExecutor) Class() contract.ExecutorClass {
	return contract.ExecutorClassAPI
}
func (m *mockExecutor) Health(context.Context) (contract.HealthReport, error) {
	return contract.HealthReport{}, nil
}
func (m *mockExecutor) Capabilities(context.Context) (contract.Capabilities, error) {
	return contract.Capabilities{}, nil
}
func (m *mockExecutor) RunTask(context.Context, contract.TaskSpec) (contract.ExecutionResult, error) {
	return contract.ExecutionResult{Output: m.output}, m.err
}
func (m *mockExecutor) ResumeTask(context.Context, contract.TaskHandle, contract.ResumePacket) (contract.ExecutionResult, error) {
	return contract.ExecutionResult{}, contract.ErrNotImplemented
}
func (m *mockExecutor) CancelTask(context.Context, contract.TaskHandle) error {
	return contract.ErrNotImplemented
}
func (m *mockExecutor) EstimateCost(context.Context, contract.TaskSpec) (contract.CostEstimate, error) {
	return contract.CostEstimate{}, contract.ErrNotImplemented
}

type mockResolver struct {
	executor contract.Executor
	found    bool
}

func (m *mockResolver) Resolve(modelKey string) (contract.Executor, bool) {
	return m.executor, m.found
}

func TestNewLLMProviderWithValidExecutor(t *testing.T) {
	resolver := &mockResolver{
		executor: &mockExecutor{output: `{"skill_key":"test","confidence":0.9}`},
		found:    true,
	}
	provider := NewLLMProvider(Config{ModelKey: "gpt-test"}, resolver)
	resp, err := provider(context.Background(), Prompt{System: "test", User: "test"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(resp.Body) == 0 {
		t.Error("expected non-empty body")
	}
	if string(resp.Body) != `{"skill_key":"test","confidence":0.9}` {
		t.Errorf("body = %q, want %q", string(resp.Body), `{"skill_key":"test","confidence":0.9}`)
	}
}

func TestNewLLMProviderMissingResolver(t *testing.T) {
	provider := NewLLMProvider(Config{ModelKey: "gpt-test"}, nil)
	resp, err := provider(context.Background(), Prompt{System: "test", User: "test"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(resp.Body) == 0 {
		t.Error("expected non-empty error response body")
	}
}

func TestNewLLMProviderModelNotFound(t *testing.T) {
	resolver := &mockResolver{found: false}
	provider := NewLLMProvider(Config{ModelKey: "unknown"}, resolver)
	resp, err := provider(context.Background(), Prompt{System: "test", User: "test"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(resp.Body) == 0 {
		t.Error("expected non-empty error response body")
	}
}

func TestNewLLMProviderExecutorError(t *testing.T) {
	resolver := &mockResolver{
		executor: &mockExecutor{err: context.Canceled},
		found:    true,
	}
	provider := NewLLMProvider(Config{ModelKey: "gpt-test"}, resolver)
	resp, err := provider(context.Background(), Prompt{System: "test", User: "test"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(resp.Body) == 0 {
		t.Error("expected non-empty error response body")
	}
}
