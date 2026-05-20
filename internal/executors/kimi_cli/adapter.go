package kimi_cli

import (
	"odin-os/internal/executors/contract"
	"odin-os/internal/executors/harness"
)

func NewHeadless() contract.Executor {
	return harness.NewDriver("kimi_cli_headless", "ODIN_KIMI_DRIVER", "kimi")
}
