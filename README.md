# gogent

一个基于 Golang + Eino 的 Agent Service，支持：
- 预置 `tools` / `skills`
- `session` 创建、列表、删除
- SSE 流式对话
- ReAct 执行循环（意图识别 -> todo 规划 -> tool 执行 -> 单步校验与重规划）
- 会话上下文窗口估算与自动 summary 压缩
- 前端调试页面

## 目录

- `cmd/server/main.go`: 服务入口
- `internal/agent`: ReAct 流程与 prompt
- `internal/llm/openai`: Eino `ToolCallingChatModel` 的 OpenAI-compatible 适配
- `internal/session`: session 存储与上下文
- `internal/tools`: 工具定义与执行
- `internal/skills`: 技能定义
- `internal/httpapi`: REST + SSE API
- `web`: 调试前端

## 运行

```bash
# 编辑配置文件
vim config.toml

# 或用环境变量覆盖 key
export OPENAI_API_KEY="sk-..."

# 启动
go run ./cmd/server
```

默认监听 `:8080`，访问：
- 调试页: `http://localhost:8080/`

## 配置文件（TOML）

默认读取根目录 `config.toml`，也可指定：

```bash
CONFIG_FILE=/path/to/config.toml go run ./cmd/server
```

`config.toml` 示例：

```toml
addr = ":8080"
session_db_path = "data/gogent.db"
default_model = "gpt-4o-mini"
context_threshold = 0.8
keep_recent_messages = 10
max_react_rounds = 6

[model_context_windows]
"gpt-4o-mini" = 128000
"gpt-4o" = 128000

[openai]
base_url = "https://api.openai.com/v1"
api_key = ""
timeout_seconds = 90
```

说明：
- `openai.api_key` 可留空，通过 `OPENAI_API_KEY` 环境变量注入
- `default_model` 必须在 `model_context_windows` 中存在
- `session_db_path` 是 session 持久化 SQLite 文件路径

## Session 持久化（SQLite）

session 数据已从内存存储改为 SQLite 持久化，默认库文件：`data/gogent.db`。

表设计：
- `sessions`
  - `id` (TEXT, PK)
  - `model` / `summary`
  - `accum_prompt_tokens` / `accum_completion_tokens` / `accum_total_tokens` / `accum_model_calls`
  - `created_at` / `updated_at`（RFC3339Nano UTC）
- `session_messages`
  - `id` (INTEGER, PK)
  - `session_id` (FK -> `sessions.id`, `ON DELETE CASCADE`)
  - `seq`（会话内消息序号，唯一）
  - `message_json`（完整 `schema.Message` JSON）
  - `created_at`
- `session_usages`
  - `id` (INTEGER, PK)
  - `session_id` (FK -> `sessions.id`, `ON DELETE CASCADE`)
  - `turn_index`（会话内轮次序号，唯一）
  - `turn_*`（本轮 token 与 llm call）
  - `session_*`（会话累计 token 与 llm call 快照）
  - `created_at`

索引：
- `idx_session_messages_session_seq(session_id, seq)`
- `idx_session_usages_session_turn(session_id, turn_index)`
- `idx_sessions_updated_at(updated_at DESC)`

## API

- `POST /api/health`
- `POST /api/tools`
- `POST /api/skills`
- `POST /api/sessions/list`
- `POST /api/sessions/create`
- `POST /api/sessions/get`（body: `{"id":"..."}`）
- `POST /api/sessions/delete`（body: `{"id":"..."}`）
- `POST /api/sessions/chat/stream`（SSE，body 需包含 `session_id`）

SSE 事件包括：
- `ready`
- `intent`
- `plan`
- `tool_start`
- `tool_result`
- `step_check`
- `interaction_request`
- `context_summary`
- `token`
- `generated_files`
- `final`
- `error`
- `done`

## ReAct 执行逻辑

1. 意图识别（`direct` / `react`）
2. `direct`：直接流式回答
3. `react`：
   - 生成 todo list（每项必须是已注册 tool）
   - 顺序执行 tool
   - 每步执行后让 LLM 判断 `success/done`
   - 失败时由 LLM 提供 `updated_todos` 或触发 replan
4. 结束时综合执行日志生成最终答复

## 上下文管理

- 按模型配置 context window
- 使用字符数近似 token（`chars/4`）
- 接近阈值时触发 summary 压缩
- summary 保留目标、步骤、关键事实、风险
- 压缩后仅保留最近 N 条消息

## 校验

```bash
go test ./...
```
