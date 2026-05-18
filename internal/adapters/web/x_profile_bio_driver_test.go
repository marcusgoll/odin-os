package web

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestXProfileBioDriverInvokesConfiguredCommandAndDecodesVerifiedProfileEvidence(t *testing.T) {
	requestPath := filepath.Join(t.TempDir(), "request.json")
	script := writeFixtureDriver(t, `#!/usr/bin/env bash
cat >"$ODIN_DRIVER_REQUEST_PATH"
printf '{"status":"completed","tool_key":"browser_x_profile_bio_update","summary":"Applied approved X profile bio change and verified it on the X profile page.","artifacts":{"profile_url":"https://x.com/marcusgoll","bio_verified":true,"label":"task-201-x-bio","title":"Marcus Gollahon (@marcusgoll) / X","bio":"Airline pilot building Odin OS and practical systems for aviation, family ops, and focused work.","updated_at":"2026-05-18T00:14:46Z"}}'
`)
	t.Setenv("ODIN_HUGINN_X_PROFILE_BIO_DRIVER", script)
	t.Setenv("ODIN_DRIVER_REQUEST_PATH", requestPath)

	driver := NewXProfileBioDriver()
	response, err := driver.Invoke(context.Background(), XProfileBioRequest{
		ToolKey: "browser_x_profile_bio_update",
		Input: XProfileBioInput{
			BioText:          "Airline pilot building Odin OS and practical systems for aviation, family ops, and focused work.",
			TargetURL:        "https://x.com/settings/profile",
			ProfileURL:       "https://x.com/marcusgoll",
			Label:            "task-201-x-bio",
			BrowserSessionID: "10",
			TaskID:           "201",
			RunID:            "1100",
			ApprovalID:       "6",
			WaitMS:           "4000",
			Headless:         "false",
		},
	})
	if err != nil {
		t.Fatalf("Invoke() error = %v", err)
	}
	if response.ToolKey != "browser_x_profile_bio_update" {
		t.Fatalf("ToolKey = %q, want browser_x_profile_bio_update", response.ToolKey)
	}
	if response.Artifacts["profile_url"] != "https://x.com/marcusgoll" {
		t.Fatalf("Artifacts.profile_url = %#v, want public profile URL", response.Artifacts["profile_url"])
	}
	if response.Artifacts["bio_verified"] != true {
		t.Fatalf("Artifacts.bio_verified = %#v, want true", response.Artifacts["bio_verified"])
	}

	requestBytes, err := os.ReadFile(requestPath)
	if err != nil {
		t.Fatalf("ReadFile(request) error = %v", err)
	}
	var request map[string]any
	if err := json.Unmarshal(requestBytes, &request); err != nil {
		t.Fatalf("request json = %v", err)
	}
	input := request["input"].(map[string]any)
	if input["bio"] != "Airline pilot building Odin OS and practical systems for aviation, family ops, and focused work." {
		t.Fatalf("input.bio = %q, want approved bio text", input["bio"])
	}
	if _, ok := input["bio_text"]; ok {
		t.Fatalf("input contains legacy bio_text key: %#v", input)
	}
	if input["browser_session_id"] != "10" {
		t.Fatalf("input.browser_session_id = %q, want saved session 10", input["browser_session_id"])
	}
	if input["profile_url"] != "https://x.com/marcusgoll" {
		t.Fatalf("input.profile_url = %q, want public X profile URL", input["profile_url"])
	}
}

func TestXProfileBioDriverFailsClosedWithoutCommand(t *testing.T) {
	t.Setenv("ODIN_HUGINN_X_PROFILE_BIO_DRIVER", "")

	driver := NewXProfileBioDriver()
	if _, err := driver.Invoke(context.Background(), XProfileBioRequest{ToolKey: "browser_x_profile_bio_update"}); err == nil {
		t.Fatal("Invoke() error = nil, want missing driver config failure")
	}
}

func TestXProfileBioDriverFailsClosedOnNonCompletedStatus(t *testing.T) {
	script := writeFixtureDriver(t, `#!/usr/bin/env bash
printf '{"status":"failed","tool_key":"browser_x_profile_bio_update","summary":"profile bio update incomplete","artifacts":{"profile_url":"https://x.com/marcusgoll","bio_verified":false}}'
`)
	t.Setenv("ODIN_HUGINN_X_PROFILE_BIO_DRIVER", script)

	driver := NewXProfileBioDriver()
	if _, err := driver.Invoke(context.Background(), XProfileBioRequest{
		ToolKey: "browser_x_profile_bio_update",
		Input: XProfileBioInput{
			BioText:          "Airline pilot building Odin OS and practical systems for aviation, family ops, and focused work.",
			ProfileURL:       "https://x.com/marcusgoll",
			BrowserSessionID: "10",
			Label:            "task-201-x-bio",
		},
	}); err == nil {
		t.Fatal("Invoke() error = nil, want non-completed status failure")
	}
}
