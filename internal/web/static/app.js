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

  // Вердикты в стиле контест-платформ: [код, название].
  const verdictNames = {
    checking: ['CH', 'Проверяется'],
    passed: ['OK', 'Зачтено'],
    failed: ['WA', 'Неверный ответ'],
    compile_error: ['CE', 'Ошибка компиляции'],
    timeout: ['TL', 'Лимит времени'],
    runtime_error: ['RE', 'Ошибка выполнения'],
    lint_failed: ['LF', 'Замечания линтера'],
    rejected: ['RJ', 'Отклонено'],
    internal_error: ['IE', 'Внутренняя ошибка'],
  };

  const stageNames = {
    lint: 'Линтер',
    compile: 'Компиляция',
    test: 'Тесты',
  };

  function verdictText(status) {
    const v = verdictNames[status] || [status, status];
    return `${v[0]} · ${v[1]}`;
  }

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
      const badge = document.createElement('span');
      badge.className = 'status-badge status-' + a.status;
      badge.textContent = verdictText(a.status);
      summary.append(`Попытка #${attempts.length - idx} `);
      summary.appendChild(badge);
      const testsSuffix = a.total_tests > 0 ? ` · ${a.passed_tests}/${a.total_tests} тестов` : '';
      summary.append(document.createTextNode(`${testsSuffix} · ${new Date(a.created_at).toLocaleString()}`));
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

  function showChecking() {
    const panel = document.getElementById('result-panel');
    panel.classList.remove('hidden');
    const badge = document.getElementById('result-status');
    badge.textContent = verdictText('checking');
    badge.className = 'status-badge status-checking';
    document.getElementById('result-tests').textContent = '';
    document.getElementById('result-stages').innerHTML = '';
    document.getElementById('result-output').textContent =
      'Посылка принята. Проверка займёт от нескольких секунд до пары минут: линтер → компиляция → тесты.';
    document.getElementById('failed-block').classList.add('hidden');
    document.getElementById('lint-block').classList.add('hidden');
    syncEditorSize();
  }

  function renderStages(stages) {
    const list = document.getElementById('result-stages');
    list.innerHTML = '';
    (stages || []).forEach((s) => {
      const li = document.createElement('li');
      li.className = 'stage-item stage-' + s.status;
      const mark = s.status === 'ok' ? '✓' : s.status === 'skipped' ? '—' : '✗';
      const name = stageNames[s.name] || s.name;
      li.textContent = s.detail ? `${mark} ${name}: ${s.detail}` : `${mark} ${name}`;
      list.appendChild(li);
    });
  }

  // Сколько символов теста показывать в панели до замены на кнопку скачивания.
  const CASE_DISPLAY_LIMIT = 2000;

  function renderFailedDetails(attempt) {
    const details = attempt.details;
    const block = document.getElementById('failed-block');
    const list = document.getElementById('failed-list');
    list.innerHTML = '';
    const sources = (details && details.failed_test_sources) || [];
    const cases = (details && details.failed_cases) || [];
    if (!sources.length && !cases.length) {
      block.classList.add('hidden');
      return;
    }
    block.classList.remove('hidden');
    sources.slice(0, 1).forEach((s) => {
      const det = document.createElement('details');
      det.className = 'failed-item';
      const summary = document.createElement('summary');
      summary.textContent = `Тест ${s.name}`;
      const pre = document.createElement('pre');
      const code = document.createElement('code');
      code.className = 'language-go';
      code.textContent = s.source;
      pre.appendChild(code);
      det.append(summary, pre);
      list.appendChild(det);
      enhanceContent(det);
    });
    cases.slice(0, 1).forEach((c) => {
      const det = document.createElement('details');
      det.className = 'failed-item';
      const summary = document.createElement('summary');
      summary.textContent = `Тест ${c.name}`;
      det.appendChild(summary);
      [
        ['Вход', c.input, 'input'],
        ['Ожидаемый вывод', c.expected, 'expected'],
        ['Фактический вывод', c.actual, ''],
      ].forEach(([label, text, part]) => {
        const labelEl = document.createElement('div');
        labelEl.className = 'case-label';
        labelEl.textContent = label;
        det.appendChild(labelEl);
        const shown = text || '';
        if (!shown) {
          const empty = document.createElement('div');
          empty.className = 'case-empty';
          empty.textContent = '(пусто)';
          det.appendChild(empty);
          return;
        }
        if (shown.length > CASE_DISPLAY_LIMIT) {
          const note = document.createElement('div');
          note.className = 'case-empty';
          note.textContent = part
            ? 'вывод большой — скачайте файл ниже'
            : 'вывод большой — прогоните тест локально, чтобы увидеть его целиком';
          det.appendChild(note);
          return;
        }
        const pre = document.createElement('pre');
        pre.className = 'output-pre';
        pre.textContent = shown;
        det.appendChild(pre);
      });
      // Полные вход и эталон отдаёт сервер (сырые файлы теста, без обрезок);
      // ссылки появляются только когда часть не поместилась inline.
      ['input', 'expected'].forEach((part) => {
        const field = part === 'input' ? c.input : c.expected;
        if (!field || field.length <= CASE_DISPLAY_LIMIT) return;
        const a = document.createElement('a');
        a.className = 'btn btn-link case-download';
        a.href = `/api/v1/attempts/${attempt.id}/failed-test/${part}`;
        a.setAttribute('download', '');
        a.textContent = part === 'input' ? 'Скачать вход (.txt)' : 'Скачать выход (.txt)';
        det.appendChild(a);
      });
      list.appendChild(det);
    });
  }

  function showResult(attempt) {
    const panel = document.getElementById('result-panel');
    panel.classList.remove('hidden');
    const badge = document.getElementById('result-status');
    badge.textContent = verdictText(attempt.status);
    badge.className = 'status-badge status-' + attempt.status;
    document.getElementById('result-tests').textContent =
      attempt.total_tests > 0 ? `Пройдено тестов: ${attempt.passed_tests} из ${attempt.total_tests}` : '';
    renderStages(attempt.details && attempt.details.stages);
    const outEl = document.getElementById('result-output');
    outEl.textContent = attempt.output || '';
    outEl.classList.toggle('hidden', !attempt.output);
    renderFailedDetails(attempt);

    const lintBlock = document.getElementById('lint-block');
    const lintList = document.getElementById('lint-list');
    lintList.innerHTML = '';
    if (attempt.lint_warnings && attempt.lint_warnings.length) {
      lintBlock.classList.remove('hidden');
      attempt.lint_warnings.forEach((w) => {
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

  function renderMessages(messages) {
    const box = document.getElementById('chat-messages');
    box.innerHTML = '';
    (messages || []).forEach((m) => addMessage(m.role, m.agent_role, m.content, m.content_html));
    updateSuggestions();
  }

  async function loadState() {
    try {
      const resp = await fetch(`/api/v1/tasks/${taskID}/state`);
      if (!resp.ok) return;
      const data = await resp.json();
      renderAttempts(data.attempts || []);
      renderMessages(data.messages || []);
    } catch (err) {
      console.error('loadState', err);
    }
  }

  async function pollAttempt(attemptId) {
    const btn = document.getElementById('submit-btn');
    for (let i = 0; i < 150; i++) {
      await new Promise((resolve) => setTimeout(resolve, 2000));
      let data = null;
      try {
        const resp = await fetch(`/api/v1/tasks/${taskID}/state`);
        if (resp.ok) data = await resp.json();
      } catch (err) {
        console.error('pollAttempt', err);
      }
      if (!data) continue;
      renderAttempts(data.attempts || []);
      renderMessages(data.messages || []);
      const attempt = (data.attempts || []).find((x) => x.id === attemptId);
      if (attempt && attempt.status !== 'checking') {
        showResult(attempt);
        btn.disabled = false;
        btn.textContent = 'Проверить решение';
        return;
      }
    }
    alert('Проверка занимает слишком много времени. Обновите страницу позже — результат появится в истории посылок.');
    btn.disabled = false;
    btn.textContent = 'Проверить решение';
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
        btn.disabled = false;
        btn.textContent = 'Проверить решение';
        return;
      }
      solutionOpen = true;
      chatOpen = true;
      applyLayout();
      showChecking();
      await loadState();
      pollAttempt(data.attempt_id);
    } catch (err) {
      alert('Сетевая ошибка при проверке');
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
