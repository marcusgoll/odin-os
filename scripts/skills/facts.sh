#!/usr/bin/env bash
set -euo pipefail

payload=''
if [ -t 0 ]; then
  payload=''
else
  payload="$(cat)"
fi

python3 -c 'import json, shlex, shutil, subprocess, sys
raw = sys.argv[1] if len(sys.argv) > 1 else ""
command = "list"
if raw.strip():
    try:
        payload = json.loads(raw)
    except Exception:
        payload = {}

    input_payload = payload.get("input") if isinstance(payload, dict) else None
    candidates = []
    if isinstance(input_payload, dict):
        candidates.append(input_payload.get("command"))
    if isinstance(payload, dict):
        candidates.append(payload.get("command"))

    for candidate in candidates:
        if isinstance(candidate, str):
            value = candidate.strip()
            if value:
                command = value
                break
parts = shlex.split(command) if command else ["list"]

fallback_hint = (
    "Install with npm install -g @avcodes/facts or "
    "curl -fsSL https://raw.githubusercontent.com/av/facts/main/install.sh | sh"
)

facts_cmd = shutil.which("facts")
if not facts_cmd:
    print(
        json.dumps(
            {
                "status": "error",
                "summary": "facts CLI not available",
                "output": {
                    "command": command,
                    "exit_code": 1,
                    "installed": False,
                    "result": fallback_hint,
                },
            }
        )
    )
    raise SystemExit(0)

execution = [facts_cmd, *parts]
result = subprocess.run(execution, capture_output=True, text=True)

stdout = (result.stdout or "").strip()
stderr = (result.stderr or "").strip()
combined = "\n".join(part for part in (stdout, stderr) if part)

print(
    json.dumps(
        {
            "status": "ok" if result.returncode == 0 else "error",
            "summary": "facts command completed" if result.returncode == 0 else "facts command failed",
            "output": {
                "command": command,
                "exit_code": result.returncode,
                "installed": True,
                "result": combined,
            },
        }
    )
)
' "${payload}"
