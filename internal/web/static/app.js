// Veritas — small progressive enhancements, no framework.
(function () {
  // Task progress polling
  const box = document.querySelector('[data-task]');
  if (box) {
    const id = box.dataset.task;
    const log = document.getElementById('tasklog');
    const status = document.getElementById('taskstatus');
    const tick = async () => {
      try {
        const r = await fetch('/t/' + id + '/json');
        const t = await r.json();
        log.textContent = (t.log || []).join('\n');
        log.scrollTop = log.scrollHeight;
        if (t.status === 'done') {
          status.innerHTML = '✓ Concluído — a abrir…';
          setTimeout(() => { location.href = t.redirect || '/'; }, 700);
          return;
        }
        if (t.status === 'error') {
          status.innerHTML = '<span style="color:var(--red)">✗ Erro: ' + escapeHTML(t.error) + '</span>';
          document.getElementById('taskback').style.display = 'inline-flex';
          return;
        }
      } catch (e) { /* retry */ }
      setTimeout(tick, 1500);
    };
    tick();
  }
  function escapeHTML(s) { return String(s).replace(/[&<>"']/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c])); }

  // Confirm dialogs
  document.querySelectorAll('[data-confirm]').forEach(el => {
    el.addEventListener('click', e => { if (!confirm(el.dataset.confirm)) e.preventDefault(); });
  });

  // Guided wizard
  const wz = document.querySelector('.wizard');
  if (wz) {
    const steps = [...wz.querySelectorAll('.step')];
    const dots = [...document.querySelectorAll('.steps span')];
    let i = 0;
    const show = () => {
      steps.forEach((s, k) => s.classList.toggle('on', k === i));
      dots.forEach((s, k) => s.classList.toggle('on', k === i));
      wz.querySelector('[data-prev]').style.visibility = i === 0 ? 'hidden' : 'visible';
      wz.querySelector('[data-next]').style.display = i === steps.length - 1 ? 'none' : 'inline-flex';
      wz.querySelector('[data-go]').style.display = i === steps.length - 1 ? 'inline-flex' : 'none';
    };
    wz.querySelector('[data-prev]').addEventListener('click', e => { e.preventDefault(); if (i > 0) { i--; show(); } });
    wz.querySelector('[data-next]').addEventListener('click', e => { e.preventDefault(); if (i < steps.length - 1) { i++; show(); } });
    show();
  }

  // Add rows (profile editor)
  document.querySelectorAll('[data-add]').forEach(btn => {
    btn.addEventListener('click', e => {
      e.preventDefault();
      const tpl = document.getElementById(btn.dataset.add);
      const target = document.getElementById(btn.dataset.target);
      if (tpl && target) target.insertAdjacentHTML('beforeend', tpl.innerHTML.replaceAll('__N__', String(Date.now() % 100000)));
    });
  });

  // Asset form: toggle fields by kind
  const kind = document.getElementById('asset-kind');
  if (kind) {
    const upd = () => document.querySelectorAll('[data-kind]').forEach(el => {
      el.style.display = el.dataset.kind.split(' ').includes(kind.value) ? '' : 'none';
    });
    kind.addEventListener('change', upd); upd();
  }

  // Copy buttons
  document.querySelectorAll('[data-copy]').forEach(btn => {
    btn.addEventListener('click', e => {
      e.preventDefault();
      const el = document.getElementById(btn.dataset.copy);
      navigator.clipboard.writeText(el.value || el.textContent).then(() => { btn.textContent = 'Copiado ✓'; });
    });
  });
})();
