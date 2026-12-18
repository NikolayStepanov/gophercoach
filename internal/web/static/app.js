(function () {
  const labID = document.body.dataset.labId;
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

  document.querySelectorAll('.tab-btn').forEach((btn) => {
    btn.addEventListener('click', () => {
      document.querySelectorAll('.tab-btn').forEach((b) => b.classList.remove('active'));
      document.querySelectorAll('.tab-content').forEach((c) => c.classList.remove('active'));
      btn.classList.add('active');
      document.getElementById('tab-' + btn.dataset.tab).classList.add('active');
    });
  });

  document.getElementById('file-input').addEventListener('change', (e) => {
    const file = e.target.files[0];
    if (!file) return;
    const reader = new FileReader();
    reader.onload = () => editor.setValue(String(reader.result));
    reader.readAsText(file);
  });

  function addMessage(role, agentRole, content) {
    const box = document.getElementById('chat-messages');
    const div = document.createElement('div');
    div.className = 'msg ' + (role === 'user' ? 'msg-user' : 'msg-assistant');
    const label = document.createElement('span');
    label.className = 'msg-role';
    label.textContent = roleNames[role === 'user' ? 'user' : agentRole] || 'Агент';
    div.appendChild(label);
    div.appendChild(document.createTextNode(content));
    box.appendChild(div);
    box.scrollTop = box.scrollHeight;
  }

  function renderAttempts(attempts) {
    document.getElementById('attempt-count').textContent = String(attempts.length);
    const list = document.getElementById('attempts-list');
    list.innerHTML = '';
    if (!attempts.length) {
      list.innerHTML = '<p class="muted">Попыток пока нет.</p>';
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
    });
    if (window.hljs) {
      list.querySelectorAll('pre code').forEach((el) => hljs.highlightElement(el));
    }
  }

  const handle = document.getElementById('editor-resize-handle');
  const savedHeight = Number(localStorage.getItem('editorHeight'));
  if (savedHeight >= 150) editor.setSize(null, Math.min(savedHeight, window.innerHeight * 0.75));
  handle.addEventListener('mousedown', (e) => {
    e.preventDefault();
    handle.classList.add('dragging');
    const startY = e.clientY;
    const startHeight = editor.getWrapperElement().offsetHeight;
    const onMove = (ev) => {
      const height = Math.max(150, Math.min(startHeight + ev.clientY - startY, window.innerHeight * 0.75));
      editor.setSize(null, height);
    };
    const onUp = () => {
      handle.classList.remove('dragging');
      localStorage.setItem('editorHeight', String(editor.getWrapperElement().offsetHeight));
      window.removeEventListener('mousemove', onMove);
      window.removeEventListener('mouseup', onUp);
    };
    window.addEventListener('mousemove', onMove);
    window.addEventListener('mouseup', onUp);
  });

  document.getElementById('result-close').addEventListener('click', () => {
    document.getElementById('result-panel').classList.add('hidden');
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
  }

  async function loadState() {
    try {
      const resp = await fetch(`/api/v1/labs/${labID}/state`);
      if (!resp.ok) return;
      const data = await resp.json();
      renderAttempts(data.attempts || []);
      document.getElementById('chat-messages').innerHTML = '';
      (data.messages || []).forEach((m) => addMessage(m.role, m.agent_role, m.content));
    } catch (err) {
      console.error('loadState', err);
    }
  }

  document.getElementById('submit-btn').addEventListener('click', async () => {
    const btn = document.getElementById('submit-btn');
    btn.disabled = true;
    btn.textContent = 'Проверяю…';
    try {
      const resp = await fetch(`/api/v1/labs/${labID}/submit`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ code: editor.getValue() }),
      });
      const data = await resp.json();
      if (!resp.ok) {
        alert(data.error || 'Ошибка проверки');
        return;
      }
      showResult(data.result);
      addMessage('assistant', data.agent_role, data.reply);
      await loadState();
    } catch (err) {
      alert('Сетевая ошибка при проверке');
    } finally {
      btn.disabled = false;
      btn.textContent = 'Проверить решение';
    }
  });

  document.getElementById('chat-form').addEventListener('submit', async (e) => {
    e.preventDefault();
    const input = document.getElementById('chat-input');
    const text = input.value.trim();
    if (!text) return;
    addMessage('user', 'user', text);
    input.value = '';
    try {
      const resp = await fetch(`/api/v1/labs/${labID}/chat`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ message: text }),
      });
      const data = await resp.json();
      if (!resp.ok) {
        addMessage('assistant', 'orchestrator', data.error || 'Ошибка отправки сообщения');
        return;
      }
      addMessage('assistant', data.agent_role, data.reply);
    } catch (err) {
      addMessage('assistant', 'orchestrator', 'Сетевая ошибка. Попробуйте ещё раз.');
    }
  });

  loadState();
})();
