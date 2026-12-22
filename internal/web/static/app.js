(function () {
  const taskID = document.body.dataset.taskId;
  if (!taskID) return;
  const LAYOUT_KEY = 'gophercoach.layout.v1';

  const editor = CodeMirror.fromTextArea(document.getElementById('code-editor'), {
    mode: 'text/x-go',
    lineNumbers: true,
    indentUnit: 4,
    tabSize: 4,
    indentWithTabs: true,
    lineWrapping: false,
  });

  const roleNames = {
    user: 'Вы',
    tutor: 'Обучающий агент',
    hint: 'Агент подсказок',
    comprehension: 'Контроль понимания',
    orchestrator: 'Ассистент',
  };

  const panels = {
    materials: document.getElementById('panel-materials'),
    solution: document.getElementById('panel-solution'),
    chat: document.getElementById('panel-chat'),
  };
  const tabContents = {
    task: document.getElementById('tab-task'),
    history: document.getElementById('tab-history'),
  };

  let activeInfoTab = null;
  let solutionOpen = false;
  let chatOpen = true;
  let chatSending = false;

  function loadLayout() {
    try {
      const raw = localStorage.getItem(LAYOUT_KEY);
      if (!raw) return;
      const saved = JSON.parse(raw);
      activeInfoTab = saved.info === 'task' || saved.info === 'history' ? saved.info : null;
      solutionOpen = Boolean(saved.solution);
      chatOpen = Boolean(saved.chat);
    } catch (err) {
      console.warn('loadLayout', err);
    }
  }

  function saveLayout() {
    try {
      localStorage.setItem(LAYOUT_KEY, JSON.stringify({
        info: activeInfoTab,
        solution: solutionOpen,
        chat: chatOpen,
      }));
    } catch (err) {
      console.warn('saveLayout', err);
    }
  }

  function syncEditorSize() {
    if (!solutionOpen) return;
    const height = document.getElementById('editor-wrap').clientHeight;
    if (height > 0) editor.setSize(null, height);
    editor.refresh();
  }

  function applyLayout() {
    document.querySelectorAll('.tab-btn').forEach((btn) => {
      const tab = btn.dataset.tab;
      let active = chatOpen;
      if (tab === 'task' || tab === 'history') active = activeInfoTab === tab;
      else if (tab === 'solution') active = solutionOpen;
      btn.classList.toggle('active', active);
      btn.setAttribute('aria-pressed', String(active));
    });

    panels.materials.hidden = activeInfoTab === null;
    tabContents.task.hidden = activeInfoTab !== 'task';
    tabContents.history.hidden = activeInfoTab !== 'history';
    panels.solution.hidden = !solutionOpen;
    panels.chat.hidden = !chatOpen;

    document.getElementById('workspace-empty').hidden = activeInfoTab !== null || solutionOpen || chatOpen;
    saveLayout();
    syncEditorSize();
  }

  document.querySelectorAll('.tab-btn').forEach((btn) => {
    btn.addEventListener('click', () => {
      const tab = btn.dataset.tab;
      if (tab === 'task' || tab === 'history') {
        activeInfoTab = activeInfoTab === tab ? null : tab;
      } else if (tab === 'solution') {
        solutionOpen = !solutionOpen;
      } else if (tab === 'chat') {
        chatOpen = !chatOpen;
      }
      applyLayout();
    });
  });

  window.addEventListener('resize', syncEditorSize);

  function enhanceContent(root) {
    if (window.hljs) {
      root.querySelectorAll('pre code').forEach((el) => {
        if (!el.dataset.highlighted) hljs.highlightElement(el);
      });
    }
    if (window.katex) {
      root.querySelectorAll('.math-inline, .math-display').forEach((el) => {
        if (el.dataset.rendered) return;
        katex.render(el.textContent, el, {
          displayMode: el.classList.contains('math-display'),
          throwOnError: false,
        });
        el.dataset.rendered = '1';
      });
    }
  }

  document.getElementById('file-input').addEventListener('change', (e) => {
    const file = e.target.files[0];
    if (!file) return;
    const reader = new FileReader();
    reader.onload = () => {
      editor.setValue(String(reader.result));
      syncEditorSize();
    };
    reader.readAsText(file);
  });

  function updateSuggestions() {
    const box = document.getElementById('chat-messages');
    const hasMessages = box.querySelector('.msg') !== null;
    document.getElementById('chat-suggestions').hidden = hasMessages;
    const hint = document.getElementById('chat-empty-hint');
    if (!hasMessages && !hint) {
      const empty = document.createElement('p');
      empty.id = 'chat-empty-hint';
      empty.className = 'chat-empty-hint';
      empty.textContent = 'Задайте вопрос по теории, попросите подсказку или выберите один из вопросов ниже.';
      box.appendChild(empty);
    } else if (hasMessages && hint) {
      hint.remove();
    }
  }

  function addMessage(role, agentRole, content, contentHTML) {
    const box = document.getElementById('chat-messages');
    const div = document.createElement('div');
    div.className = 'msg ' + (role === 'user' ? 'msg-user' : 'msg-assistant');
    const label = document.createElement('span');
    label.className = 'msg-role';
    label.textContent = roleNames[role === 'user' ? 'user' : agentRole] || 'Агент';
    const body = document.createElement('div');
    body.className = 'msg-body';
    if (role === 'assistant' && contentHTML) {
      body.innerHTML = contentHTML;
      enhanceContent(body);
    } else {
      body.textContent = content;
    }
    div.appendChild(label);
    div.appendChild(body);
    box.appendChild(div);
    box.scrollTop = box.scrollHeight;
    updateSuggestions();
  }

  function renderAttempts(attempts) {
    document.getElementById('attempt-count').textContent = String(attempts.length);
    const list = document.getElementById('attempts-list');
    list.innerHTML = '';
    if (!attempts.length) {
      list.innerHTML = '<p class="muted">Посылок пока нет.</p>';
      return;
    }
    attempts.slice().reverse().forEach((a, idx) => {
      const det = document.createElement('details');
      det.className = 'attempt-card';
      const summary = document.createElement('summary');
      summary.textContent = `Попытка #${attempts.length - idx} — ${a.status} (${a.passed_tests}/${a.total_tests}) · ${new Date(a.created_at).toLocaleString()}`;
      det.appendChild(summary);
      const pre = document.createElement('pre');
      const code = document.createElement('code');
      code.className = 'language-go';
      code.textContent = a.code;
      pre.appendChild(code);
      det.appendChild(pre);
      list.appendChild(det);
      enhanceContent(det);
    });
  }

  document.getElementById('result-close').addEventListener('click', () => {
    document.getElementById('result-panel').classList.add('hidden');
    syncEditorSize();
  });

  function showResult(res) {
    const panel = document.getElementById('result-panel');
    panel.classList.remove('hidden');
    const badge = document.getElementById('result-status');
    badge.textContent = res.status;
    badge.className = 'status-badge status-' + res.status;
    document.getElementById('result-tests').textContent = `Пройдено тестов: ${res.passed} из ${res.total}`;
    document.getElementById('result-output').textContent = res.output || '';

    const lintBlock = document.getElementById('lint-block');
    const lintList = document.getElementById('lint-list');
    lintList.innerHTML = '';
    if (res.lint_warnings && res.lint_warnings.length) {
      lintBlock.classList.remove('hidden');
      res.lint_warnings.forEach((w) => {
        const li = document.createElement('li');
        li.className = 'lint-item';
        li.textContent = `Строка ${w.line} (${w.linter}): ${w.message}`;
        li.addEventListener('click', () => {
          editor.setCursor({ line: Math.max(0, w.line - 1), ch: Math.max(0, w.column - 1) });
          editor.focus();
        });
        lintList.appendChild(li);
      });
    } else {
      lintBlock.classList.add('hidden');
    }
    syncEditorSize();
  }

  async function loadState() {
    try {
      const resp = await fetch(`/api/v1/tasks/${taskID}/state`);
      if (!resp.ok) return;
      const data = await resp.json();
      renderAttempts(data.attempts || []);
      document.getElementById('chat-messages').innerHTML = '';
      (data.messages || []).forEach((m) => addMessage(m.role, m.agent_role, m.content, m.content_html));
      updateSuggestions();
    } catch (err) {
      console.error('loadState', err);
    }
  }

  document.getElementById('submit-btn').addEventListener('click', async () => {
    const btn = document.getElementById('submit-btn');
    btn.disabled = true;
    btn.textContent = 'Проверяю…';
    try {
      const resp = await fetch(`/api/v1/tasks/${taskID}/submit`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ code: editor.getValue() }),
      });
      const data = await resp.json();
      if (!resp.ok) {
        if (resp.status === 401) {
          alert(data.error || 'Сессия истекла. Войдите заново.');
          window.location.href = '/login';
          return;
        }
        alert(data.error || 'Ошибка проверки');
        return;
      }
      solutionOpen = true;
      chatOpen = true;
      applyLayout();
      showResult(data.result);
      await loadState();
    } catch (err) {
      alert('Сетевая ошибка при проверке');
    } finally {
      btn.disabled = false;
      btn.textContent = 'Проверить решение';
    }
  });

  async function sendChat(text) {
    const message = text.trim();
    if (!message || chatSending) return;
    chatSending = true;
    const input = document.getElementById('chat-input');
    const submitBtn = document.querySelector('#chat-form button[type="submit"]');
    submitBtn.disabled = true;
    input.value = '';
    addMessage('user', 'user', message);
    try {
      const resp = await fetch(`/api/v1/tasks/${taskID}/chat`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ message }),
      });
      const data = await resp.json();
      if (!resp.ok) {
        if (resp.status === 401) {
          addMessage('assistant', 'orchestrator', (data.error || 'Сессия истекла.') + ' Перенаправляю на страницу входа…');
          setTimeout(() => { window.location.href = '/login'; }, 1200);
          return;
        }
        addMessage('assistant', 'orchestrator', data.error || 'Ошибка отправки сообщения');
        return;
      }
      addMessage('assistant', data.agent_role, data.reply, data.reply_html);
    } catch (err) {
      addMessage('assistant', 'orchestrator', 'Сетевая ошибка. Попробуйте ещё раз.');
    } finally {
      chatSending = false;
      submitBtn.disabled = false;
    }
  }

  document.getElementById('chat-form').addEventListener('submit', (e) => {
    e.preventDefault();
    sendChat(document.getElementById('chat-input').value);
  });

  document.querySelectorAll('.suggestion-btn').forEach((btn) => {
    btn.addEventListener('click', () => sendChat(btn.dataset.question || btn.textContent));
  });

  loadLayout();
  applyLayout();
  enhanceContent(tabContents.task);
  updateSuggestions();
  loadState();
})();
