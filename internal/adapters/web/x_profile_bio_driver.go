package web

import (
	"context"
	"strings"
)

const xProfileBioDriverEnvVar = "ODIN_HUGINN_X_PROFILE_BIO_DRIVER"
const xProfileBioToolKey = "browser_x_profile_bio_update"

type XProfileBioInput struct {
	BioText          string `json:"bio"`
	TargetURL        string `json:"target_url,omitempty"`
	ProfileURL       string `json:"profile_url,omitempty"`
	Label            string `json:"label"`
	BrowserSessionID string `json:"browser_session_id,omitempty"`
	TaskID           string `json:"task_id,omitempty"`
	RunID            string `json:"run_id,omitempty"`
	ApprovalID       string `json:"approval_id,omitempty"`
	ScreenshotPath   string `json:"screenshot_path,omitempty"`
	WaitMS           string `json:"wait_ms,omitempty"`
	Headless         string `json:"headless,omitempty"`
}

type XProfileBioRequest struct {
	ToolKey string           `json:"tool_key"`
	Input   XProfileBioInput `json:"input"`
}

type XProfileBioDriver struct {
	EnvVar string
}

func NewXProfileBioDriver() XProfileBioDriver {
	return XProfileBioDriver{EnvVar: xProfileBioDriverEnvVar}
}

func (driver XProfileBioDriver) Invoke(ctx context.Context, request XProfileBioRequest) (Response, error) {
	if request.ToolKey == "" {
		request.ToolKey = xProfileBioToolKey
	}

	requestBytes, err := marshalDriverRequest(request)
	if err != nil {
		return Response{}, err
	}

	return invokeDriverCommand(ctx, driver.envVar(), requestBytes, request.ToolKey)
}

func (driver XProfileBioDriver) envVar() string {
	if strings.TrimSpace(driver.EnvVar) == "" {
		return xProfileBioDriverEnvVar
	}
	return driver.EnvVar
}
