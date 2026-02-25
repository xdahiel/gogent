const state = {
  sessions: [],
  activeSessionId: null,
  streaming: false,
};

const els = {
  sessionList: document.getElementById('session-list'),
  newSessionBtn: document.getElementById('new-session-btn'),
  modelInput: document.getElementById('model-input'),
  activeSessionTitle: document.getElementById('active-session-title'),
  statusPill: document.getElementById('status-pill'),
  events: document.getElementById('events'),
  messageInput: document.getElementById('message-input'),
  sendBtn: document.getElementById('send-btn'),
  toolsList: document.getElementById('tools-list'),
  skillsList: document.getElementById('skills-list'),
  eventTpl: document.getElementById('event-line-template'),
};

function setStatus(text, live = false) {
  els.statusPill.textContent = text;
  els.statusPill.classList.toggle('live', live);
}

function appendEvent(tag, payload) {
  const node = els.eventTpl.content.firstElementChild.cloneNode(true);
  node.querySelector('.event-tag').textContent = tag;
  const content = typeof payload === 'string' ? payload : JSON.stringify(payload, null, 2);
  node.querySelector('.event-content').textContent = content;
  els.events.appendChild(node);
  els.events.scrollTop = els.events.scrollHeight;
}

async function jsonFetch(url, options = {}) {
  const resp = await fetch(url, {
    headers: { 'Content-Type': 'application/json' },
    ...options,
  });
  const data = await resp.json().catch(() => ({}));
  if (!resp.ok) {
    throw new Error(data.error || `HTTP ${resp.status}`);
  }
  return data;
}

async function loadCatalog() {
  const [toolsResp, skillsResp] = await Promise.all([
    jsonFetch('/api/tools'),
    jsonFetch('/api/skills'),
  ]);

  els.toolsList.innerHTML = '';
  for (const tool of toolsResp.items || []) {
    const card = document.createElement('article');
    card.className = 'catalog-item';
    const params = tool.ParamsOneOf ? '<div class="content">has params schema</div>' : '';
    card.innerHTML = `
      <div class="name">${tool.Name}</div>
      <div class="desc">${tool.Desc || ''}</div>
      ${params}
    `;
    els.toolsList.appendChild(card);
  }

  els.skillsList.innerHTML = '';
  for (const skill of skillsResp.items || []) {
    const card = document.createElement('article');
    card.className = 'catalog-item';
    card.innerHTML = `
      <div class="name">${skill.name}</div>
      <div class="desc">${skill.description || ''}</div>
      <div class="content">${skill.content || ''}</div>
    `;
    els.skillsList.appendChild(card);
  }
}

function renderSessions() {
  els.sessionList.innerHTML = '';
  for (const sess of state.sessions) {
    const li = document.createElement('li');
    li.className = 'session-item';
    if (sess.id === state.activeSessionId) {
      li.classList.add('active');
    }

    const created = new Date(sess.updated_at).toLocaleString();
    li.innerHTML = `
      <strong>${sess.id}</strong>
      <div class="session-meta">model: ${sess.model || ''}</div>
      <div class="session-meta">updated: ${created}</div>
      <div class="session-meta">${(sess.summary || '').slice(0, 48)}</div>
      <button class="btn btn-danger" data-delete="1">Delete</button>
    `;

    li.addEventListener('click', (e) => {
      if (e.target && e.target.dataset.delete === '1') {
        e.stopPropagation();
        deleteSession(sess.id).catch((err) => appendEvent('ui.error', err.message));
        return;
      }
      state.activeSessionId = sess.id;
      renderSessions();
      loadSessionDetail(sess.id).catch((err) => appendEvent('ui.error', err.message));
    });

    els.sessionList.appendChild(li);
  }
}

async function loadSessions() {
  const data = await jsonFetch('/api/sessions');
  state.sessions = data.items || [];
  if (!state.activeSessionId && state.sessions.length > 0) {
    state.activeSessionId = state.sessions[0].id;
  }
  renderSessions();
}

async function createSession() {
  const model = els.modelInput.value.trim();
  const sess = await jsonFetch('/api/sessions', {
    method: 'POST',
    body: JSON.stringify({ model }),
  });
  state.activeSessionId = sess.id;
  await loadSessions();
  await loadSessionDetail(sess.id);
}

async function deleteSession(id) {
  await jsonFetch(`/api/sessions/${encodeURIComponent(id)}`, { method: 'DELETE' });
  if (state.activeSessionId === id) {
    state.activeSessionId = null;
    els.events.innerHTML = '';
  }
  await loadSessions();
}

async function loadSessionDetail(id) {
  const sess = await jsonFetch(`/api/sessions/${encodeURIComponent(id)}`);
  els.activeSessionTitle.textContent = `Session ${sess.id}`;
  els.events.innerHTML = '';
  for (const msg of sess.messages || []) {
    appendEvent(`history.${msg.role}`, msg.content || '');
  }
}

async function sendMessage() {
  const message = els.messageInput.value.trim();
  if (!message || !state.activeSessionId || state.streaming) {
    return;
  }

  state.streaming = true;
  setStatus('streaming', true);
  els.sendBtn.disabled = true;
  appendEvent('user', message);
  els.messageInput.value = '';

  const model = els.modelInput.value.trim();
  const resp = await fetch(`/api/sessions/${encodeURIComponent(state.activeSessionId)}/chat/stream`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ message, model }),
  });

  if (!resp.ok || !resp.body) {
    const text = await resp.text();
    appendEvent('http.error', text || `HTTP ${resp.status}`);
    state.streaming = false;
    setStatus('idle');
    els.sendBtn.disabled = false;
    return;
  }

  const reader = resp.body.getReader();
  const decoder = new TextDecoder('utf-8');
  let buffer = '';
  let finalText = '';

  const consumeEvent = (raw) => {
    const lines = raw.split('\n');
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
    const dataText = dataLines.join('\n');
    let dataObj;
    try {
      dataObj = JSON.parse(dataText);
    } catch {
      dataObj = dataText;
    }

    if (event === 'token' && dataObj?.content) {
      finalText += dataObj.content;
    } else {
      appendEvent(event, dataObj);
    }

    if (event === 'final') {
      finalText = dataObj?.content || finalText;
    }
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

  if (finalText) {
    appendEvent('assistant', finalText);
  }

  state.streaming = false;
  setStatus('idle', false);
  els.sendBtn.disabled = false;
  await loadSessions();
}

els.newSessionBtn.addEventListener('click', () => {
  createSession().catch((err) => appendEvent('ui.error', err.message));
});
els.sendBtn.addEventListener('click', () => {
  sendMessage().catch((err) => {
    appendEvent('stream.error', err.message);
    state.streaming = false;
    setStatus('idle');
    els.sendBtn.disabled = false;
  });
});
els.messageInput.addEventListener('keydown', (e) => {
  if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') {
    sendMessage().catch((err) => appendEvent('stream.error', err.message));
  }
});

(async function boot() {
  try {
    await Promise.all([loadCatalog(), loadSessions()]);
    if (!state.activeSessionId) {
      await createSession();
    } else {
      await loadSessionDetail(state.activeSessionId);
    }
    setStatus('idle');
  } catch (err) {
    appendEvent('boot.error', err.message || String(err));
  }
})();
