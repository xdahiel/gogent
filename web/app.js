const state = {
  sessions: [],
  activeSessionId: null,
  streaming: false,
  debugVisible: true,
  execRounds: [],
  execMessageNode: null,
  lastTokenUsage: null,
  clientContext: null,
};

const LIMITS = {
  maxRenderedHistoryMessages: 120,
  maxDebugEvents: 160,
  maxDebugPayloadChars: 6000,
  maxToolResultChars: 20000,
  maxTodoPreviewChars: 1200,
};

const els = {
  sessionList: document.getElementById('session-list'),
  newSessionBtn: document.getElementById('new-session-btn'),
  modelInput: document.getElementById('model-input'),
  activeSessionTitle: document.getElementById('active-session-title'),
  sessionSubtitle: document.getElementById('session-subtitle'),
  tokenUsagePill: document.getElementById('token-usage-pill'),
  statusPill: document.getElementById('status-pill'),
  toggleDebugBtn: document.getElementById('toggle-debug-btn'),
  debugPanel: document.getElementById('debug-panel'),
  execBoard: document.getElementById('exec-board'),
  debugEvents: document.getElementById('debug-events'),
  clearDebugBtn: document.getElementById('clear-debug-btn'),
  chatMessages: document.getElementById('chat-messages'),
  messageInput: document.getElementById('message-input'),
  sendBtn: document.getElementById('send-btn'),
  toolsList: document.getElementById('tools-list'),
  skillsList: document.getElementById('skills-list'),
  messageTpl: document.getElementById('message-template'),
  debugTpl: document.getElementById('debug-line-template'),
};

const ACCOUNT_ID_STORAGE_KEY = 'gogent_account_id';
const DEFAULT_LANGUAGE = 'zh-CN';
const DEFAULT_REGION = 'cn-beijing';
const INTERACTION_MESSAGE_PREFIX = '__interaction_request__:';

function getOrCreateAccountId() {
  const existing = localStorage.getItem(ACCOUNT_ID_STORAGE_KEY);
  if (existing && existing.trim()) {
    return existing.trim();
  }
  let generated = '';
  if (window.crypto && typeof window.crypto.randomUUID === 'function') {
    generated = window.crypto.randomUUID();
  } else {
    generated = `acct_${Date.now()}_${Math.random().toString(36).slice(2, 10)}`;
  }
  localStorage.setItem(ACCOUNT_ID_STORAGE_KEY, generated);
  return generated;
}

function initClientContext() {
  const language = DEFAULT_LANGUAGE;
  const region = DEFAULT_REGION;
  const accountId = getOrCreateAccountId();
  state.clientContext = {
    language,
    region,
    accountId,
  };
}

function clientContextHeaders(extraHeaders = {}) {
  const ctx = state.clientContext || {
    language: DEFAULT_LANGUAGE,
    region: DEFAULT_REGION,
    accountId: 'unknown',
  };
  return {
    ...extraHeaders,
    'X-Client-Language': ctx.language,
    'X-Client-Region': ctx.region,
    'X-Account-ID': ctx.accountId,
  };
}

function setStatus(text, live = false) {
  els.statusPill.textContent = text;
  els.statusPill.classList.toggle('live', live);
}

function setTokenUsage(usage) {
  const normalized = normalizeUsageSnapshot(usage || {});
  state.lastTokenUsage = usage ? normalized : null;
  if (!usage) {
    els.tokenUsagePill.textContent = 'turn: - / - / - | session: -';
    return;
  }
  const turnIn = normalized.turn_prompt_tokens;
  const turnOut = normalized.turn_completion_tokens;
  const turnTotal = normalized.turn_total_tokens;
  const sessionTotal = normalized.session_total_tokens;
  els.tokenUsagePill.textContent = `turn: ${turnIn} / ${turnOut} / ${turnTotal} | session: ${sessionTotal}`;
}

function normalizeUsageSnapshot(raw) {
  const turnPrompt = Number(raw?.turn_prompt_tokens ?? raw?.prompt_tokens ?? 0);
  const turnCompletion = Number(raw?.turn_completion_tokens ?? raw?.completion_tokens ?? 0);
  const turnTotal = Number(raw?.turn_total_tokens ?? raw?.total_tokens ?? (turnPrompt + turnCompletion));
  const turnCalls = Number(raw?.turn_model_calls ?? raw?.model_calls ?? 0);
  const sessionPrompt = Number(raw?.session_prompt_tokens ?? turnPrompt);
  const sessionCompletion = Number(raw?.session_completion_tokens ?? turnCompletion);
  const sessionTotal = Number(raw?.session_total_tokens ?? turnTotal);
  const sessionCalls = Number(raw?.session_model_calls ?? turnCalls);
  return {
    turn_prompt_tokens: turnPrompt,
    turn_completion_tokens: turnCompletion,
    turn_total_tokens: turnTotal,
    turn_model_calls: turnCalls,
    session_prompt_tokens: sessionPrompt,
    session_completion_tokens: sessionCompletion,
    session_total_tokens: sessionTotal,
    session_model_calls: sessionCalls,
  };
}

function buildTokenUsageMarkdown(usage) {
  const normalized = normalizeUsageSnapshot(usage || {});
  return [
    '#### Token Usage',
    `- turn input: **${normalized.turn_prompt_tokens}**`,
    `- turn output: **${normalized.turn_completion_tokens}**`,
    `- turn total: **${normalized.turn_total_tokens}**`,
    `- turn llm calls: **${normalized.turn_model_calls}**`,
    `- session input: **${normalized.session_prompt_tokens}**`,
    `- session output: **${normalized.session_completion_tokens}**`,
    `- session total: **${normalized.session_total_tokens}**`,
    `- session llm calls: **${normalized.session_model_calls}**`,
  ].join('\n');
}

function appendTokenUsageMessage(usage) {
  appendMessage('system', buildTokenUsageMarkdown(usage), 'token-usage');
}

function normalizeGeneratedFileItems(raw) {
  if (!Array.isArray(raw)) return [];
  return raw
    .map((item) => {
      const filename = normalizeText(item?.filename, '');
      const content = normalizeText(item?.content, '');
      const language = normalizeText(item?.language, 'python');
      if (!filename || !content) return null;
      return { filename, content, language };
    })
    .filter(Boolean);
}

function buildGeneratedFilesMarkdown(payload) {
  const items = normalizeGeneratedFileItems(payload?.items);
  if (items.length === 0) {
    return '';
  }
  const lines = ['### Generated Code Files'];
  items.forEach((item, idx) => {
    lines.push(`${idx + 1}. \`${item.filename}\``);
    lines.push(item.content);
  });
  return lines.join('\n\n');
}

function appendGeneratedFilesMessage(payload) {
  const markdown = normalizeText(payload?.markdown, buildGeneratedFilesMarkdown(payload));
  if (!markdown) return;
  appendMessage('system', markdown, 'generated-files');
}

function isGeneratedFilesMarkdown(text) {
  return normalizeText(text, '').startsWith('### Generated Code Files');
}

function disableInteractionActions(container) {
  if (!container) return;
  const controls = container.querySelectorAll('button, input, textarea, select');
  controls.forEach((control) => {
    control.disabled = true;
  });
}

function normalizeInteractionPayload(raw) {
  const payload = raw && typeof raw === 'object' ? raw : {};
  const fields = Array.isArray(payload.fields) ? payload.fields.filter((f) => f && typeof f === 'object') : [];
  const actions = Array.isArray(payload.actions) ? payload.actions.filter((a) => a && typeof a === 'object') : [];
  return {
    interactionId: normalizeText(payload.interaction_id, ''),
    kind: normalizeText(payload.kind, 'general'),
    title: normalizeText(payload.title, '需要你的输入'),
    description: normalizeText(payload.description, ''),
    context: payload.context && typeof payload.context === 'object' ? payload.context : {},
    fields,
    actions,
    submitLabel: normalizeText(payload.submit_label, '提交'),
  };
}

function parsePersistedInteractionPayload(text) {
  const raw = normalizeText(text, '');
  if (!raw.startsWith(INTERACTION_MESSAGE_PREFIX)) {
    return null;
  }
  const jsonText = raw.slice(INTERACTION_MESSAGE_PREFIX.length).trim();
  if (!jsonText) {
    return null;
  }
  try {
    const parsed = JSON.parse(jsonText);
    if (!parsed || typeof parsed !== 'object') {
      return null;
    }
    return parsed;
  } catch {
    return null;
  }
}

function buildInteractionMarkdown(payload) {
  const lines = [`### ${payload.title}`];
  if (payload.description) {
    lines.push(payload.description);
  }
  const reason = normalizeText(payload?.context?.reason, '');
  if (reason) {
    lines.push(`- reason: ${reason}`);
  }
  const command = normalizeText(payload?.context?.command, '');
  if (command) {
    lines.push('- command:');
    lines.push('```bash');
    lines.push(command);
    lines.push('```');
  }
  if (payload.fields.length > 0) {
    lines.push('- 请填写表单后提交。');
  }
  return lines.join('\n');
}

function createInteractionField(field) {
  const name = normalizeText(field?.name, '');
  if (!name) return null;

  const type = normalizeText(field?.type, 'text');
  const labelText = normalizeText(field?.label, name);
  const required = !!field?.required;
  const placeholder = normalizeText(field?.placeholder, '');
  const defaultValue = field?.default;

  const wrapper = document.createElement('label');
  wrapper.className = 'interaction-field';
  wrapper.dataset.required = required ? '1' : '0';
  wrapper.dataset.fieldType = type;
  wrapper.dataset.fieldName = name;

  const title = document.createElement('span');
  title.className = 'interaction-label';
  title.textContent = required ? `${labelText} *` : labelText;
  wrapper.appendChild(title);

  let control = null;
  if (type === 'textarea') {
    control = document.createElement('textarea');
    control.rows = 3;
  } else if (type === 'select') {
    control = document.createElement('select');
    const options = Array.isArray(field?.options) ? field.options : [];
    options.forEach((opt) => {
      const value = normalizeText(opt?.value, '');
      const label = normalizeText(opt?.label, value || '-');
      if (!value) return;
      const option = document.createElement('option');
      option.value = value;
      option.textContent = label;
      control.appendChild(option);
    });
    if (required && !control.value) {
      const option = document.createElement('option');
      option.value = '';
      option.textContent = '请选择';
      option.selected = true;
      control.insertBefore(option, control.firstChild);
    }
  } else if (type === 'checkbox') {
    control = document.createElement('input');
    control.type = 'checkbox';
    control.checked = !!defaultValue;
  } else {
    control = document.createElement('input');
    control.type = 'text';
  }
  control.name = name;
  control.classList.add('interaction-input');
  if (placeholder && type !== 'checkbox') {
    control.placeholder = placeholder;
  }
  if (defaultValue != null && type !== 'checkbox') {
    control.value = String(defaultValue);
  }
  wrapper.appendChild(control);
  return wrapper;
}

function collectInteractionValues(form, payload) {
  const values = {};
  let firstError = '';

  payload.fields.forEach((field) => {
    const name = normalizeText(field?.name, '');
    if (!name) return;
    const control = form.elements.namedItem(name);
    if (!control) return;

    const type = normalizeText(field?.type, 'text');
    let value = '';
    if (type === 'checkbox') {
      value = !!control.checked;
    } else {
      value = normalizeText(control.value, '');
    }

    const required = !!field?.required;
    if (required) {
      const invalid = (type === 'checkbox' && !value) || (type !== 'checkbox' && value === '');
      if (invalid && !firstError) {
        firstError = `${normalizeText(field?.label, name)} 为必填项`;
      }
    }
    values[name] = value;
  });

  return { values, error: firstError };
}

function buildInteractionResponseMessage(payload, actionValue, values) {
  if (payload.kind === 'consent') {
    const decision = normalizeText(actionValue, normalizeText(values?.decision, 'deny'));
    const comment = normalizeText(values?.comment, '');
    const reason = normalizeText(payload?.context?.reason, '');
    const command = normalizeText(payload?.context?.command, '');
    const agreed = decision === 'approve' || decision === 'allow' || decision === 'yes';
    let message = agreed ? '我同意授权继续该步骤。' : '我拒绝该授权请求，请改用不涉及用户信息的方案。';
    if (reason) {
      message += `\n原因：${reason}`;
    }
    if (command) {
      message += `\n命令：\n\`\`\`bash\n${command}\n\`\`\``;
    }
    if (comment) {
      message += `\n补充：${comment}`;
    }
    return message;
  }

  const body = {
    interaction_id: payload.interactionId,
    kind: payload.kind,
    action: normalizeText(actionValue, ''),
    values: values || {},
  };
  return `用户提交了交互表单结果：\n\`\`\`json\n${safeJSONStringify(body)}\n\`\`\``;
}

async function submitInteractionForm(payload, form, actionValue, errorNode, containerNode) {
  const { values, error } = collectInteractionValues(form, payload);
  if (error) {
    errorNode.textContent = error;
    return;
  }
  errorNode.textContent = '';
  disableInteractionActions(containerNode);
  const message = buildInteractionResponseMessage(payload, actionValue, values);
  try {
    await sendMessage(message);
  } catch (err) {
    appendDebug('interaction.error', err?.message || String(err));
  }
}

function appendInteractionRequestMessage(rawPayload) {
  const payload = normalizeInteractionPayload(rawPayload);
  const extraClass = payload.kind === 'consent' ? 'consent-request interaction-request' : 'interaction-request';
  const node = appendMessage('system', buildInteractionMarkdown(payload), extraClass);
  const contentEl = node.querySelector('.content');
  if (!contentEl) return;

  const form = document.createElement('form');
  form.className = 'interaction-form';
  form.addEventListener('submit', (e) => {
    e.preventDefault();
    submitInteractionForm(payload, form, '', errorNode, form);
  });

  payload.fields.forEach((field) => {
    const row = createInteractionField(field);
    if (row) {
      form.appendChild(row);
    }
  });

  const errorNode = document.createElement('div');
  errorNode.className = 'interaction-error';
  form.appendChild(errorNode);

  const actions = document.createElement('div');
  actions.className = 'interaction-actions';

  if (payload.actions.length > 0) {
    payload.actions.forEach((action) => {
      const btn = document.createElement('button');
      btn.type = 'button';
      const style = normalizeText(action?.style, '');
      btn.className = style === 'primary' ? 'btn btn-primary' : 'btn';
      btn.textContent = normalizeText(action?.label, '提交');
      btn.addEventListener('click', () => {
        submitInteractionForm(payload, form, normalizeText(action?.value, ''), errorNode, form);
      });
      actions.appendChild(btn);
    });
  }

  const submitBtn = document.createElement('button');
  submitBtn.type = 'submit';
  submitBtn.className = 'btn';
  submitBtn.textContent = payload.submitLabel;
  actions.appendChild(submitBtn);

  form.appendChild(actions);
  contentEl.appendChild(form);
}

function roleLabel(role) {
  switch (role) {
    case 'user':
      return 'You';
    case 'assistant':
      return 'Assistant';
    case 'tool':
      return 'Tool';
    default:
      return 'System';
  }
}

function appendMessage(role, content, extraClass = '') {
  const node = els.messageTpl.content.firstElementChild.cloneNode(true);
  node.classList.add(role);
  if (extraClass) {
    node.classList.add(extraClass);
  }
  node.querySelector('.role').textContent = roleLabel(role);
  const useMarkdown = shouldRenderMarkdown(role, extraClass);
  node.dataset.markdown = useMarkdown ? '1' : '0';
  setMessageContent(node, content || '', useMarkdown);
  els.chatMessages.appendChild(node);
  els.chatMessages.scrollTop = els.chatMessages.scrollHeight;
  return node;
}

function updateMessage(node, content) {
  if (!node) return;
  const useMarkdown = node.dataset.markdown === '1';
  setMessageContent(node, content || '', useMarkdown);
  els.chatMessages.scrollTop = els.chatMessages.scrollHeight;
}

function updateMessageMarkdown(node, markdown) {
  if (!node) return;
  node.dataset.markdown = '1';
  setMessageContent(node, markdown || '', true);
  els.chatMessages.scrollTop = els.chatMessages.scrollHeight;
}

function setMessageContent(node, content, markdown) {
  const contentEl = node.querySelector('.content');
  if (!contentEl) return;
  contentEl.classList.toggle('md', !!markdown);
  if (markdown) {
    contentEl.innerHTML = renderMarkdown(content || '');
  } else {
    contentEl.textContent = content || '';
  }
}

function shouldRenderMarkdown(role, extraClass) {
  if (extraClass && extraClass.includes('exec-trace')) {
    return true;
  }
  return role === 'assistant' || role === 'system';
}

function appendDebug(tag, payload) {
  const node = els.debugTpl.content.firstElementChild.cloneNode(true);
  node.querySelector('.tag').textContent = tag;
  const raw = typeof payload === 'string' ? payload : safeJSONStringify(payload);
  node.querySelector('.content').textContent = truncateText(raw, LIMITS.maxDebugPayloadChars);
  els.debugEvents.appendChild(node);
  while (els.debugEvents.childElementCount > LIMITS.maxDebugEvents) {
    els.debugEvents.removeChild(els.debugEvents.firstElementChild);
  }
  els.debugEvents.scrollTop = els.debugEvents.scrollHeight;
}

function resetExecutionState() {
  state.execRounds = [];
  state.execMessageNode = null;
  renderExecutionBoard();
}

function ensureRound(roundNumber) {
  const n = Number.isFinite(Number(roundNumber)) ? Number(roundNumber) : 0;
  let round = state.execRounds.find((r) => r.round === n);
  if (!round) {
    round = {
      round: n,
      todos: [],
      todoMap: {},
      note: '',
    };
    state.execRounds.push(round);
    state.execRounds.sort((a, b) => a.round - b.round);
  }
  return round;
}

function todoKey(td, index = 0) {
  const id = normalizeText(td?.id, '');
  if (id) return id;
  const toolName = normalizeText(td?.tool_name, '');
  if (toolName) return `${toolName}#${index}`;
  return `todo#${index}`;
}

function upsertTodo(round, td, index = 0) {
  const key = todoKey(td, index);
  let item = round.todoMap[key];
  if (!item) {
    item = {
      key,
      id: normalizeText(td?.id, key),
      toolName: normalizeText(td?.tool_name, '-'),
      reason: normalizeText(td?.reason, ''),
      args: td?.args || {},
      status: 'pending',
      result: '',
      error: '',
      durationMs: null,
      checkReason: '',
    };
    round.todoMap[key] = item;
    round.todos.push(item);
  }

  item.id = normalizeText(td?.id, item.id);
  item.toolName = normalizeText(td?.tool_name, item.toolName);
  item.reason = normalizeText(td?.reason, item.reason);
  if (td?.args && typeof td.args === 'object') {
    item.args = td.args;
  }
  return item;
}

function handlePlanEvent(data) {
  const round = ensureRound(data?.round);
  const todos = Array.isArray(data?.todos) ? data.todos : [];
  const nextMap = {};
  const nextTodos = [];

  todos.forEach((td, i) => {
    const key = todoKey(td, i);
    const existing = round.todoMap[key];
    const item = existing || {
      key,
      id: normalizeText(td?.id, key),
      toolName: normalizeText(td?.tool_name, '-'),
      reason: normalizeText(td?.reason, ''),
      args: td?.args || {},
      status: 'pending',
      result: '',
      error: '',
      durationMs: null,
      checkReason: '',
    };

    item.id = normalizeText(td?.id, item.id);
    item.toolName = normalizeText(td?.tool_name, item.toolName);
    item.reason = normalizeText(td?.reason, item.reason);
    item.args = td?.args && typeof td.args === 'object' ? td.args : item.args;
    if (!existing) {
      item.status = 'pending';
    }

    nextMap[key] = item;
    nextTodos.push(item);
  });

  round.todoMap = nextMap;
  round.todos = nextTodos;
  round.note = normalizeText(data?.fallback_reason, round.note);
  renderExecutionBoard();
  refreshExecutionMessage('planning');
}

function handleToolStartEvent(data) {
  const round = ensureRound(data?.round);
  const td = data?.todo || {};
  const todo = upsertTodo(round, td, Number(data?.todo_index) || 0);
  todo.status = 'running';
  renderExecutionBoard();
  refreshExecutionMessage('running');
}

function handleToolResultEvent(data) {
  const round = ensureRound(data?.round);
  const td = data?.todo || {};
  const todo = upsertTodo(round, td);
  todo.durationMs = typeof data?.duration_ms === 'number' ? data.duration_ms : todo.durationMs;
  todo.result = truncateText(normalizeText(data?.result, ''), LIMITS.maxToolResultChars);
  todo.error = normalizeText(data?.error, '');
  todo.status = todo.error ? 'failed' : 'succeeded';
  renderExecutionBoard();
  refreshExecutionMessage(todo.error ? 'failed' : 'running');
}

function handleStepCheckEvent(data) {
  const round = ensureRound(data?.round);
  const td = data?.todo || {};
  const check = data?.check || {};
  const todo = upsertTodo(round, td);

  todo.checkReason = normalizeText(check?.reason, '');
  if (check?.done) {
    todo.status = 'done';
  } else if (check?.success) {
    todo.status = 'succeeded';
  } else {
    todo.status = 'failed';
  }

  if (Array.isArray(check?.updated_todos) && check.updated_todos.length > 0) {
    round.note = 'Planner updated todo list after failure.';
  }
  renderExecutionBoard();
  refreshExecutionMessage(check?.done ? 'done' : (check?.success ? 'running' : 'failed'));
}

function handleNoToolFallbackEvent(data) {
  const round = ensureRound(0);
  round.note = normalizeText(data?.reason, 'No applicable tool; fallback with executable guidance.');
  renderExecutionBoard();
  refreshExecutionMessage('fallback');
}

function statusText(status) {
  switch (status) {
    case 'running':
      return 'running';
    case 'succeeded':
      return 'succeeded';
    case 'done':
      return 'done';
    case 'failed':
      return 'failed';
    default:
      return 'pending';
  }
}

function createTextDiv(className, text) {
  const div = document.createElement('div');
  div.className = className;
  div.textContent = text;
  return div;
}

function createPre(className, text) {
  const pre = document.createElement('pre');
  pre.className = className;
  pre.textContent = text;
  return pre;
}

function createExpandablePre(label, text, className = 'todo-pre') {
  const raw = normalizeText(text, '');
  if (!raw) {
    return createPre(className, `${label}:`);
  }
  if (raw.length <= LIMITS.maxTodoPreviewChars) {
    return createPre(className, `${label}: ${raw}`);
  }

  const details = document.createElement('details');
  details.className = 'todo-details';
  const summary = document.createElement('summary');
  summary.textContent = `${label}: ${truncateText(raw, LIMITS.maxTodoPreviewChars)}`;
  details.appendChild(summary);
  details.appendChild(createPre(className, raw));
  return details;
}

function renderExecutionBoard() {
  els.execBoard.innerHTML = '';

  if (!state.execRounds.length) {
    const empty = document.createElement('div');
    empty.className = 'exec-empty';
    empty.textContent = 'No plan/tool execution yet for this turn.';
    els.execBoard.appendChild(empty);
    return;
  }

  for (const round of state.execRounds) {
    const card = document.createElement('section');
    card.className = 'exec-round';

    const header = document.createElement('div');
    header.className = 'exec-round-header';
    header.appendChild(createTextDiv('exec-round-title', round.round > 0 ? `Round ${round.round}` : 'Fallback'));
    header.appendChild(createTextDiv('exec-round-title', `${round.todos.length} todo(s)`));
    card.appendChild(header);

    if (round.note) {
      card.appendChild(createTextDiv('exec-round-note', round.note));
    }

    const list = document.createElement('ul');
    list.className = 'todo-list';

    for (const todo of round.todos) {
      const item = document.createElement('li');
      item.className = `todo-item status-${todo.status}`;

      const head = document.createElement('div');
      head.className = 'todo-head';
      head.appendChild(createTextDiv('todo-name', `${todo.id} | ${todo.toolName}`));
      head.appendChild(createTextDiv('todo-status', statusText(todo.status)));
      item.appendChild(head);

      const body = document.createElement('div');
      body.className = 'todo-body';
      if (todo.reason) {
        body.appendChild(createTextDiv('todo-meta', `reason: ${todo.reason}`));
      }
      body.appendChild(createExpandablePre('args', safeJSONStringify(todo.args)));
      if (todo.durationMs != null) {
        body.appendChild(createTextDiv('todo-meta', `duration: ${todo.durationMs}ms`));
      }
      if (todo.result) {
        body.appendChild(createExpandablePre('result', todo.result));
      }
      if (todo.error) {
        body.appendChild(createExpandablePre('error', todo.error));
      }
      if (todo.checkReason) {
        body.appendChild(createExpandablePre('check', todo.checkReason));
      }
      item.appendChild(body);

      list.appendChild(item);
    }
    card.appendChild(list);
    els.execBoard.appendChild(card);
  }
}

function ensureExecutionMessageNode() {
  if (state.execMessageNode && document.body.contains(state.execMessageNode)) {
    return state.execMessageNode;
  }
  const node = appendMessage('system', '', 'exec-trace');
  node.querySelector('.role').textContent = 'Planner';
  state.execMessageNode = node;
  return node;
}

function refreshExecutionMessage(stage = 'running') {
  const node = ensureExecutionMessageNode();
  updateMessageMarkdown(node, buildExecutionMarkdown(stage));
}

function buildExecutionMarkdown(stage) {
  const lines = [];
  lines.push('### Execution Status');
  lines.push(`- stage: **${stage}**`);

  if (!state.execRounds.length) {
    lines.push('- no plan yet');
    return lines.join('\n');
  }

  for (const round of state.execRounds) {
    const title = round.round > 0 ? `Round ${round.round}` : 'Fallback';
    lines.push('');
    lines.push(`#### ${title}`);
    if (round.note) {
      lines.push(`- note: ${round.note}`);
    }

    if (!round.todos.length) {
      lines.push('- no todo');
      continue;
    }

    round.todos.forEach((todo, idx) => {
      const status = statusText(todo.status);
      lines.push(`${idx + 1}. \`${todo.id}\` / \`${todo.toolName}\` - **${status}**`);
      if (todo.reason) {
        lines.push(`   - reason: ${todo.reason}`);
      }
      if (todo.durationMs != null) {
        lines.push(`   - duration: ${todo.durationMs}ms`);
      }
      const argsRaw = safeJSONStringify(todo.args || {});
      lines.push('   - args:');
      lines.push('```json');
      lines.push(truncateText(argsRaw, LIMITS.maxTodoPreviewChars));
      lines.push('```');

      if (todo.result) {
        lines.push('   - result:');
        lines.push('```text');
        lines.push(truncateText(todo.result, LIMITS.maxTodoPreviewChars));
        lines.push('```');
      }
      if (todo.error) {
        lines.push(`   - error: ${truncateText(todo.error, LIMITS.maxTodoPreviewChars)}`);
      }
      if (todo.checkReason) {
        lines.push(`   - check: ${truncateText(todo.checkReason, LIMITS.maxTodoPreviewChars)}`);
      }
    });
  }
  return lines.join('\n');
}

async function jsonFetch(url, options = {}) {
  const inputHeaders = options.headers && typeof options.headers === 'object' ? options.headers : {};
  const { headers: _ignoredHeaders, ...restOptions } = options;
  const method = options.method || 'POST';
  const body = Object.prototype.hasOwnProperty.call(options, 'body') ? options.body : '{}';
  const resp = await fetch(url, {
    ...restOptions,
    method,
    body,
    headers: clientContextHeaders({ 'Content-Type': 'application/json', ...inputHeaders }),
  });
  const data = await resp.json().catch(() => ({}));
  if (!resp.ok) {
    throw new Error(data.error || `HTTP ${resp.status}`);
  }
  return data;
}

function normalizeText(text, fallback = '') {
  if (typeof text !== 'string') return fallback;
  const t = text.trim();
  return t || fallback;
}

function truncateText(text, maxChars) {
  if (typeof text !== 'string') return '';
  if (text.length <= maxChars) return text;
  return `${text.slice(0, maxChars)}\n\n... [truncated ${text.length - maxChars} chars]`;
}

function safeJSONStringify(value) {
  try {
    return JSON.stringify(value, null, 2);
  } catch {
    return String(value);
  }
}

function renderMarkdown(md) {
  const source = String(md || '').replace(/\r\n/g, '\n');
  const codeBlocks = [];

  const escaped = escapeHTML(source).replace(/```([a-zA-Z0-9_-]+)?\n([\s\S]*?)```/g, (_m, lang, code) => {
    const block = `<pre class="md-code"><code class="lang-${lang || 'text'}">${code}</code></pre>`;
    const marker = `@@CODE_BLOCK_${codeBlocks.length}@@`;
    codeBlocks.push(block);
    return marker;
  });

  const lines = escaped.split('\n');
  const html = [];
  let inUl = false;
  let inOl = false;

  const closeLists = () => {
    if (inUl) {
      html.push('</ul>');
      inUl = false;
    }
    if (inOl) {
      html.push('</ol>');
      inOl = false;
    }
  };

  for (let rawLine of lines) {
    let line = rawLine.trimEnd();
    if (line.trim() === '') {
      closeLists();
      continue;
    }

    const h = line.match(/^(#{1,6})\s+(.+)$/);
    if (h) {
      closeLists();
      const level = h[1].length;
      html.push(`<h${level}>${renderInlineMarkdown(h[2])}</h${level}>`);
      continue;
    }

    const ul = line.match(/^\s*[-*]\s+(.+)$/);
    if (ul) {
      if (inOl) {
        html.push('</ol>');
        inOl = false;
      }
      if (!inUl) {
        html.push('<ul>');
        inUl = true;
      }
      html.push(`<li>${renderInlineMarkdown(ul[1])}</li>`);
      continue;
    }

    const ol = line.match(/^\s*\d+\.\s+(.+)$/);
    if (ol) {
      if (inUl) {
        html.push('</ul>');
        inUl = false;
      }
      if (!inOl) {
        html.push('<ol>');
        inOl = true;
      }
      html.push(`<li>${renderInlineMarkdown(ol[1])}</li>`);
      continue;
    }

    closeLists();
    html.push(`<p>${renderInlineMarkdown(line)}</p>`);
  }
  closeLists();

  let out = html.join('\n');
  codeBlocks.forEach((block, idx) => {
    out = out.replaceAll(`@@CODE_BLOCK_${idx}@@`, block);
  });
  return out;
}

function renderInlineMarkdown(line) {
  let out = line;
  out = out.replace(/\*\*([^*]+)\*\*/g, '<strong>$1</strong>');
  out = out.replace(/`([^`\n]+)`/g, '<code>$1</code>');
  out = out.replace(/\[([^\]]+)\]\((https?:\/\/[^)]+)\)/g, '<a href="$2" target="_blank" rel="noreferrer">$1</a>');
  return out;
}

function escapeHTML(str) {
  return str
    .replaceAll('&', '&amp;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;')
    .replaceAll('\"', '&quot;')
    .replaceAll("'", '&#39;');
}

function humanTime(iso) {
  if (!iso) return '-';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '-';
  return d.toLocaleString();
}

function renderSessions() {
  els.sessionList.innerHTML = '';
  for (const sess of state.sessions) {
    const li = document.createElement('li');
    li.className = 'session-item';
    if (sess.id === state.activeSessionId) {
      li.classList.add('active');
    }

    const shortSummary = normalizeText(sess.summary, '').slice(0, 42);
    li.innerHTML = `
      <div class="session-head">
        <div class="session-title">${sess.id}</div>
        <button class="btn btn-danger session-delete" data-delete="1">Delete</button>
      </div>
      <div class="session-meta">${sess.model || '-'}</div>
      <div class="session-meta">${humanTime(sess.updated_at)}</div>
      <div class="session-meta session-summary">${shortSummary || 'No summary'}</div>
    `;

    li.addEventListener('click', (e) => {
      const target = e.target;
      if (target && target.dataset.delete === '1') {
        e.stopPropagation();
        deleteSession(sess.id).catch((err) => appendDebug('ui.error', err.message));
        return;
      }
      if (state.streaming) return;
      state.activeSessionId = sess.id;
      renderSessions();
      loadSessionDetail(sess.id).catch((err) => appendDebug('ui.error', err.message));
    });

    els.sessionList.appendChild(li);
  }
}

async function loadSessions() {
  const data = await jsonFetch('/api/sessions/list');
  state.sessions = data.items || [];
  if (!state.activeSessionId && state.sessions.length > 0) {
    state.activeSessionId = state.sessions[0].id;
  }
  renderSessions();
}

async function createSession(selectIt = true) {
  const model = els.modelInput.value.trim();
  const sess = await jsonFetch('/api/sessions/create', {
    body: JSON.stringify({ model }),
  });
  await loadSessions();
  if (selectIt) {
    state.activeSessionId = sess.id;
    renderSessions();
    await loadSessionDetail(sess.id);
  }
  return sess;
}

async function deleteSession(id) {
  await jsonFetch('/api/sessions/delete', { body: JSON.stringify({ id }) });
  if (state.activeSessionId === id) {
    state.activeSessionId = null;
    els.chatMessages.innerHTML = '';
  }
  await loadSessions();

  if (!state.activeSessionId && state.sessions.length > 0) {
    state.activeSessionId = state.sessions[0].id;
    await loadSessionDetail(state.activeSessionId);
    renderSessions();
  }
}

async function loadSessionDetail(id) {
  const sess = await jsonFetch('/api/sessions/get', { body: JSON.stringify({ id }) });

  els.activeSessionTitle.textContent = `Session ${sess.id}`;
  els.sessionSubtitle.textContent = `Model: ${sess.model || '-'} | Updated: ${humanTime(sess.updated_at)}`;
  els.modelInput.value = sess.model || els.modelInput.value;

  els.chatMessages.innerHTML = '';
  resetExecutionState();
  setTokenUsage({
    turn_prompt_tokens: 0,
    turn_completion_tokens: 0,
    turn_total_tokens: 0,
    turn_model_calls: 0,
    session_prompt_tokens: Number(sess?.accum_usage?.prompt_tokens || 0),
    session_completion_tokens: Number(sess?.accum_usage?.completion_tokens || 0),
    session_total_tokens: Number(sess?.accum_usage?.total_tokens || 0),
    session_model_calls: Number(sess?.accum_usage?.model_calls || 0),
  });
  const allMsgs = sess.messages || [];
  const allUsages = Array.isArray(sess.usages) ? sess.usages : [];
  const overflow = allMsgs.length - LIMITS.maxRenderedHistoryMessages;
  const msgs = overflow > 0 ? allMsgs.slice(-LIMITS.maxRenderedHistoryMessages) : allMsgs;
  const assistantCount = msgs.reduce((count, msg) => {
    return count + (normalizeText(msg?.role, '') === 'assistant' ? 1 : 0);
  }, 0);
  const usageOffset = Math.max(0, allUsages.length - assistantCount);
  let usagePos = usageOffset;

  if (msgs.length === 0) {
    appendMessage('system', allUsages.length > 0 ? '历史消息已压缩，仅展示 token 统计。' : '开始一段新的对话吧。');
    for (let i = usageOffset; i < allUsages.length; i++) {
      appendTokenUsageMessage(allUsages[i]);
    }
    return;
  }

  if (overflow > 0) {
    appendMessage('system', `历史消息较多，已仅展示最近 ${LIMITS.maxRenderedHistoryMessages} 条（省略 ${overflow} 条）。`);
  }

  for (const msg of msgs) {
    const role = normalizeText(msg.role, 'system');
    const text = normalizeText(msg.content, '');

    if (role === 'user') {
      if (text) {
        appendMessage('user', text);
      }
      continue;
    }

    if (role === 'assistant') {
      if (text) {
        appendMessage('assistant', text);
      }
      const usage = allUsages[usagePos];
      if (usage) {
        appendTokenUsageMessage(usage);
      }
      usagePos++;
      continue;
    }

    if (role === 'tool' && text) {
      appendMessage('tool', text);
      continue;
    }

    if (text) {
      const persistedInteraction = parsePersistedInteractionPayload(text);
      if (persistedInteraction) {
        appendInteractionRequestMessage(persistedInteraction);
        continue;
      }
      appendMessage('system', text, isGeneratedFilesMarkdown(text) ? 'generated-files' : '');
    }
  }

  for (; usagePos < allUsages.length; usagePos++) {
    appendTokenUsageMessage(allUsages[usagePos]);
  }
}

async function loadCatalog() {
  const [toolsResp, skillsResp] = await Promise.all([
    jsonFetch('/api/tools'),
    jsonFetch('/api/skills'),
  ]);

  els.toolsList.innerHTML = '';
  for (const tool of toolsResp.items || []) {
    const node = document.createElement('article');
    node.className = 'catalog-item';
    node.innerHTML = `
      <div class="name">${tool.Name || '-'}</div>
      <div class="desc">${tool.Desc || ''}</div>
    `;
    els.toolsList.appendChild(node);
  }

  els.skillsList.innerHTML = '';
  for (const skill of skillsResp.items || []) {
    const node = document.createElement('article');
    node.className = 'catalog-item';
    node.innerHTML = `
      <div class="name">${skill.name || '-'}</div>
      <div class="desc">${skill.description || ''}\n${skill.content || ''}</div>
    `;
    els.skillsList.appendChild(node);
  }
}

function parseSSEChunk(rawEvent) {
  const lines = rawEvent.split('\n');
  let event = 'message';
  const dataLines = [];

  for (const line of lines) {
    if (line.startsWith('event:')) {
      event = line.slice(6).trim();
    }
    if (line.startsWith('data:')) {
      dataLines.push(line.slice(5).trim());
    }
  }

  const payloadText = dataLines.join('\n');
  try {
    return { event, data: JSON.parse(payloadText) };
  } catch {
    return { event, data: payloadText };
  }
}

async function ensureActiveSession() {
  if (state.activeSessionId) {
    return state.activeSessionId;
  }
  const sess = await createSession(true);
  return sess.id;
}

async function sendMessage(forcedMessage = '') {
  const message = normalizeText(forcedMessage, normalizeText(els.messageInput.value, ''));
  if (!message || state.streaming) return;

  await ensureActiveSession();

  state.streaming = true;
  setStatus('streaming', true);
  els.sendBtn.disabled = true;
  resetExecutionState();
  refreshExecutionMessage('planning');
  setTokenUsage({
    turn_prompt_tokens: 0,
    turn_completion_tokens: 0,
    turn_total_tokens: 0,
    turn_model_calls: 0,
    session_prompt_tokens: Number(state.lastTokenUsage?.session_prompt_tokens || 0),
    session_completion_tokens: Number(state.lastTokenUsage?.session_completion_tokens || 0),
    session_total_tokens: Number(state.lastTokenUsage?.session_total_tokens || 0),
    session_model_calls: Number(state.lastTokenUsage?.session_model_calls || 0),
  });

  appendMessage('user', message);
  if (!forcedMessage) {
    els.messageInput.value = '';
  }

  const assistantNode = appendMessage('assistant', '');
  let streamText = '';

  const model = els.modelInput.value.trim();
  const resp = await fetch('/api/sessions/chat/stream', {
    method: 'POST',
    headers: clientContextHeaders({ 'Content-Type': 'application/json' }),
    body: JSON.stringify({
      session_id: state.activeSessionId,
      message,
      model,
      language: state.clientContext?.language || DEFAULT_LANGUAGE,
      region: state.clientContext?.region || DEFAULT_REGION,
      account_id: state.clientContext?.accountId || '',
    }),
  });

  if (!resp.ok || !resp.body) {
    const text = await resp.text();
    assistantNode.classList.add('error');
    updateMessage(assistantNode, text || `HTTP ${resp.status}`);
    state.streaming = false;
    setStatus('idle');
    els.sendBtn.disabled = false;
    return;
  }

  const reader = resp.body.getReader();
  const decoder = new TextDecoder('utf-8');
  let buffer = '';
  let usageEmitted = false;
  let interactionEmitted = false;

  const consumeEvent = (ev) => {
    const { event, data } = parseSSEChunk(ev);

    if (event === 'plan') {
      handlePlanEvent(data);
    } else if (event === 'tool_start') {
      handleToolStartEvent(data);
    } else if (event === 'tool_result') {
      handleToolResultEvent(data);
    } else if (event === 'step_check') {
      handleStepCheckEvent(data);
    } else if (event === 'no_tool_fallback') {
      handleNoToolFallbackEvent(data);
    } else if (event === 'token_usage') {
      const normalized = normalizeUsageSnapshot(data || {});
      setTokenUsage(normalized);
      if (!usageEmitted) {
        appendTokenUsageMessage(normalized);
        usageEmitted = true;
      }
    } else if (event === 'interaction_request') {
      appendInteractionRequestMessage(data || {});
      refreshExecutionMessage('awaiting_user_input');
      interactionEmitted = true;
    } else if (event === 'generated_files') {
      appendGeneratedFilesMessage(data || {});
    }

    if (event === 'token' && data && typeof data.content === 'string') {
      streamText += data.content;
      updateMessage(assistantNode, streamText);
      return;
    }

    if (event === 'final') {
      const finalText = typeof data?.content === 'string' ? data.content : streamText;
      streamText = finalText || streamText;
      updateMessage(assistantNode, streamText || '(empty response)');
      if (!interactionEmitted) {
        refreshExecutionMessage('done');
      }
      return;
    }

    if (event === 'error') {
      const msg = typeof data?.message === 'string' ? data.message : String(data);
      assistantNode.classList.add('error');
      updateMessage(assistantNode, msg || 'stream error');
    }

    appendDebug(event, data);
  };

  while (true) {
    const { value, done } = await reader.read();
    if (done) break;
    buffer += decoder.decode(value, { stream: true });

    while (true) {
      const idx = buffer.indexOf('\n\n');
      if (idx < 0) break;
      const rawEvent = buffer.slice(0, idx);
      buffer = buffer.slice(idx + 2);
      if (rawEvent.trim()) {
        consumeEvent(rawEvent);
      }
    }
  }

  if (!streamText) {
    const current = assistantNode.querySelector('.content').textContent || '';
    if (!current.trim()) {
      updateMessage(assistantNode, '(empty response)');
    }
  }

  state.streaming = false;
  setStatus('idle', false);
  els.sendBtn.disabled = false;
  await loadSessions();
}

function bindEvents() {
  els.newSessionBtn.addEventListener('click', () => {
    if (state.streaming) return;
    createSession(true).catch((err) => appendDebug('ui.error', err.message));
  });

  els.sendBtn.addEventListener('click', () => {
    sendMessage().catch((err) => {
      appendDebug('stream.error', err.message || String(err));
      state.streaming = false;
      setStatus('idle', false);
      els.sendBtn.disabled = false;
    });
  });

  els.messageInput.addEventListener('keydown', (e) => {
    if (e.key === 'Enter') {
      if (e.metaKey) {
        return;
      }
      e.preventDefault();
      sendMessage().catch((err) => appendDebug('stream.error', err.message || String(err)));
    }
  });

  els.toggleDebugBtn.addEventListener('click', () => {
    state.debugVisible = !state.debugVisible;
    els.debugPanel.classList.toggle('hidden', !state.debugVisible);
  });

  els.clearDebugBtn.addEventListener('click', () => {
    els.debugEvents.innerHTML = '';
    resetExecutionState();
  });
}

(async function boot() {
  initClientContext();
  bindEvents();
  try {
    await Promise.all([loadCatalog(), loadSessions()]);
    if (!state.activeSessionId) {
      await createSession(true);
    } else {
      await loadSessionDetail(state.activeSessionId);
    }
    setStatus('idle');
  } catch (err) {
    appendDebug('boot.error', err.message || String(err));
    setStatus('error');
  }
})();
