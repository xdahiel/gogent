# AGENTS Guide (gogent)

This file helps another agent quickly understand and safely modify this project.

## 1. Project Snapshot

- Stack: Go + CloudWeGo Eino + OpenAI-compatible Responses API + SQLite + vanilla frontend.
- Purpose: A general-purpose agent service with:
  - preset `tools`
  - preset `skills`
  - session lifecycle
  - ReAct planning/execution loop
  - SSE chat streaming for UI debug/inspection

Entry point:
- `/Users/kami/workspace/gogent/cmd/server/main.go`

Core modules:
- `/Users/kami/workspace/gogent/internal/agent`
- `/Users/kami/workspace/gogent/internal/httpapi`
- `/Users/kami/workspace/gogent/internal/session`
- `/Users/kami/workspace/gogent/internal/tools`
- `/Users/kami/workspace/gogent/internal/skills`
- `/Users/kami/workspace/gogent/internal/llm/openai`
- `/Users/kami/workspace/gogent/web`

## 2. Runtime & Config

Config file:
- Default: `config.toml` in repo root
- Override path with env: `CONFIG_FILE=/path/to/config.toml`

Important config fields:
- `addr`
- `session_db_path`
- `default_model`
- `model_context_windows`
- `context_threshold`
- `keep_recent_messages`
- `max_react_rounds`
- `[openai] base_url / api_key / timeout_seconds`

Security note:
- `config.toml` is git-ignored. Do not commit real API keys.
- If `openai.api_key` is empty, service reads `OPENAI_API_KEY`.

## 3. LLM Integration Contract

Model adapter:
- `/Users/kami/workspace/gogent/internal/llm/openai/model.go`

Key points:
- Uses OpenAI-compatible **Responses API** (`POST {base_url}/responses`).
- Supports structured output via response format helpers:
  - `WithResponseFormatJSONSchema(...)`
  - `WithResponseFormatJSONObject()`
- Agent side enforces JSON exchange with schema for planner/checker/final-reply fields.

## 4. Agent Flow (ReAct-first)

Main logic:
- `/Users/kami/workspace/gogent/internal/agent/service.go`
- prompts: `/Users/kami/workspace/gogent/internal/agent/prompts.go`
- schemas: `/Users/kami/workspace/gogent/internal/agent/json_schema.go`

High-level flow per chat turn:
1. Load session + append user message.
2. Check context budget; trigger summary compression when threshold exceeded.
3. Intent classify (`direct` or `react`), but prompts bias to `react`.
4. `direct`: generate user-facing reply.
5. `react`:
   - build todo plan (tool-only todos)
   - execute tools step-by-step
   - step check (`success/done/updated_todos`)
   - replan when needed
   - fallback answer path when no suitable tool
6. Emit token usage; persist usage snapshot for this turn.

Output discipline:
- Agent <-> LLM: strict JSON/schema where required.
- Agent -> Frontend: parsed, user-facing text (not raw planner JSON unless debug event view).

## 5. Tools & Skills

Tools registry:
- `/Users/kami/workspace/gogent/internal/tools/registry.go`
- Builtin tools:
  - `/Users/kami/workspace/gogent/internal/tools/builtin.go`

Current builtin tool:
- `bash.exec`
  - args: `command`, optional `timeout_seconds`, optional `user_consent`
  - blocks sensitive info queries unless `user_consent=true`

Skills registry:
- `/Users/kami/workspace/gogent/internal/skills/registry.go`
- Default skills are static prompt templates (`research_brief`, `api_debugger`, `code_reviewer`).

## 6. Session Persistence (SQLite)

Store implementation:
- `/Users/kami/workspace/gogent/internal/session/store.go`

Tables:
- `sessions`: session meta + cumulative usage
- `session_messages`: ordered message history
- `session_usages`: per-turn usage snapshots (turn_* and session_* totals)

Behavior:
- `Get` returns both `messages` and `usages`.
- `RecordTurnUsage` atomically updates cumulative totals and inserts one turn usage row.

## 7. HTTP API Conventions (Current)

Router:
- `/Users/kami/workspace/gogent/internal/httpapi/router.go`

Convention:
- **All endpoints are POST**
- **All parameters come from JSON body**
- SSE endpoint is also POST and body carries `session_id`

Endpoints:
- `POST /api/health`
- `POST /api/tools`
- `POST /api/skills`
- `POST /api/sessions/list`
- `POST /api/sessions/create`
- `POST /api/sessions/get` body: `{ "id": "..." }`
- `POST /api/sessions/delete` body: `{ "id": "..." }`
- `POST /api/sessions/chat/stream` body includes:
  - `session_id`, `message`, optional `model`
  - `language`, `region`, `account_id`

SSE event stream includes:
- `ready`, `intent`, `plan`, `tool_start`, `tool_result`, `step_check`
- `context_summary`, `token_usage`, `token`, `no_tool_fallback`
- `final`, `error`, `done`

## 8. Frontend Debug Console

Files:
- `/Users/kami/workspace/gogent/web/index.html`
- `/Users/kami/workspace/gogent/web/app.js`
- `/Users/kami/workspace/gogent/web/styles.css`

Important UI behavior:
- Chat style layout; markdown rendering in message area.
- Enter sends; Command+Enter inserts newline.
- Left panel: session list + tools/skills.
- Right panel: execution/debug events.
- Top pill: turn/session token summary.
- On session switch, token usage cards are replayed from persisted `sess.usages`.

Client context headers/body:
- Defaults in frontend:
  - `language = zh-CN`
  - `region = cn-beijing`
  - `account_id` generated and persisted in localStorage

## 9. Dev Commands

Run:
```bash
go run ./cmd/server
```

Tests:
```bash
go test ./...
```

Quick frontend syntax check:
```bash
node --check web/app.js
```

## 10. Change Safety Checklist

Before changing APIs:
- Update both backend router and frontend request paths/body.
- Keep POST/body convention consistent.

Before changing prompts/schema:
- Keep schema strict and backward-compatible with parser.
- Ensure no raw invalid JSON can break decode paths.

Before changing session model:
- Update SQLite schema init and `Get` mapping.
- Add/adjust tests in `/Users/kami/workspace/gogent/internal/session/store_test.go`.

Before shipping:
- Run `go test ./...`.
- Verify one end-to-end chat turn in browser (plan/tool/token/final rendering).
