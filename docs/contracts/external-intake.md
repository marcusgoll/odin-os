# External Intake Contract

`odin-os` accepts external signals through Odin-owned intake surfaces. External
adapters normalize source facts, but Odin owns persistence, dedupe identity,
review, approval, promotion, and execution.

## n8n Raw Webhook Intake

Use `POST /webhooks/n8n/intake` for n8n-originated alerts, webhooks, and other
untrusted external signals that should be visible in the Intake Inbox before any
work is created.

Authentication:

- Set `ODIN_N8N_WEBHOOK_TOKEN` on the Odin service host.
- Send either `X-Odin-N8N-Token: <token>` or
  `Authorization: Bearer <token>` from n8n.
- Do not reuse `ODIN_ADMIN_TOKEN` for this path.

Request shape:

```json
{
  "schema_version": 1,
  "source": "n8n",
  "type": "alert",
  "project_key": "odin-os",
  "title": "Odin alert exporter absent",
  "external_object_id": "alertmanager:odin:exporter_absent",
  "requested_by": "n8n",
  "workflow_id": "wf-odin-alerts",
  "workflow_name": "Odin Alerts",
  "execution_id": "exec-42",
  "payload": {}
}
```

Field rules:

- `source` defaults to `n8n` and must be `n8n` when provided.
- `type` or `event_kind` is required and names the normalized signal class,
  such as `alert`, `webhook`, `ci_failure`, or `deploy_failure`.
- `title` or `subject` is required and becomes the Intake Item subject.
- `project_key` is optional and scopes the raw item when n8n already knows the
  managed project.
- `external_object_id`, `action_key`, `dedup_key`, or `execution_id` may provide
  upstream identity facts, but Odin computes and stores the final
  `odin-intake:*` dedupe key.
- `payload` defaults to `{}` and must be a JSON object when supplied.

The response contains the created Intake Item metadata and does not echo the raw
payload. Odin stores the payload under `source_facts_json` with
`payload_policy=stored_in_source_facts_json`, appends `intake.item_created`, and
does not create a Work Item, task intake row, Run Attempt, approval, dispatch, or
external mutation at webhook ingress.

## Normalized Task Intake Compatibility

`odin-os` also accepts normalized external task intake through
`odin intake enqueue`. This is the older compatibility path for already-triaged
workflows that intentionally create task-linked intake under the running Odin
service.

The normalized payload shape is:

```json
{
  "schema_version": 1,
  "source": "n8n",
  "type": "ci_failure",
  "project_key": "pbs",
  "title": "Investigate PBS CI failure",
  "action_key": "",
  "dedup_key": "ci_failure:pbs:1234",
  "requested_by": "n8n",
  "payload": {}
}
```

Field rules:

- `schema_version` is fixed at `1` for the first normalized intake contract.
- `source` is required and identifies the upstream system, such as `n8n`.
- `type` is required and names the intake class, such as `ci_failure`.
- `project_key` is required and must resolve to a registered project.
- `title` is required and becomes the human-readable task title.
- `action_key` is optional and is reserved for limited-action intake lanes.
- `dedup_key` is optional but should be populated whenever the source can provide a stable replay-safe key.
- `requested_by` defaults to `source` when the caller does not supply a more specific actor.
- `payload` is a required JSON object in the normalized intake envelope.

CLI flags:

- `odin intake enqueue --source <source> --project <key> --title <title> --type <type>`
- Optional flags: `--action-key`, `--dedup-key`, `--requested-by`, `--payload-file <path|->`, `--json`

Validation rules:

- `--source`, `--project`, `--title`, and `--type` are required.
- `--dedup-key` must be free of whitespace and control characters.
- `--payload-file` may be `-` to indicate stdin will be consumed by a later stage.
- This parser validates file-backed `--payload-file` inputs only; stdin-backed payload validation happens in the intake execution stage.
- A file-backed `--payload-file` must contain a valid JSON object.

## GitHub `odin:paused` Labels

Inbound tracker labels are source facts. `odin:paused` does not pause or resume
runtime work when it appears on an external GitHub issue. The pause/resume
contract in `docs/contracts/pause-resume.md` keeps runtime pause authority in
SQLite and permits GitHub labels only as outbound projections or stored external
evidence.

## External Adapter Rule

External adapter rule:

- External adapters may create Intake Items, external event records, or read-only evidence. They must not create executable Work Items, resolve approvals, send messages, change calendar events, publish content, purchase, delete, deploy, or mutate production systems until a source-specific resolver contract and approval policy are implemented and proven through real `odin` commands.
- Odin-owned intake processing may later promote clear low-risk read-only Intake Items into queued Work Items under core policy. That promotion is not adapter authority and still must not dispatch, execute, or mutate external systems during intake processing.
