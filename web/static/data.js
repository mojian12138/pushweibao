// The data panel of the settings page: one file carries the whole database,
// and the same file puts it back. The panel is written for someone who is
// not technical, so it says what is inside the file, what a restore does and
// what happens when the file turns out to be wrong.

// dataState keeps the counts that were read last, so that the panel can be
// drawn again after a restore without a round trip.
let dataState = null;

// dataPanel is the markup of the panel. It is put inside the settings page.
function dataPanel(info) {
  dataState = info || dataState;
  const counts = (dataState && dataState.counts) || [];
  const total = counts.reduce((sum, row) => sum + (row.count || 0), 0);
  const safety = (dataState && dataState.safety) || [];
  const latest = (dataState && dataState.latest) || {};
  const keySep = (dataState && dataState.key_separation) || null;
  return `
  <section class="panel" id="dataBackup" style="margin-top:14px">
    <div class="panel-head">
      <h2>数据备份与恢复</h2>
      <span class="muted">一个文件就是全部数据，可以随时备份，换电脑或升级前先备份一次</span>
    </div>
    ${latest.overdue ? `<div class="notice-warn data-notice"><strong>备份已逾期：</strong>最近一次备份${latest.age_hours ? `在 ${Number(latest.age_hours).toFixed(1)} 小时前` : '还没有记录'}，超过 ${latest.warn_days || 7} 天，请现在下载一次备份并保存到另一台电脑或网盘。</div>` : (latest.last_export_at ? `<p class="muted small">上次下载备份：${esc(latest.last_export_at)}${latest.age_hours ? `（${Number(latest.age_hours).toFixed(1)} 小时前）` : ''}</p>` : '')}
    ${keySep ? `<div class="notice-info data-notice"><strong>${esc(keySep.title || '主密钥需要单独备份')}</strong><p>${esc(keySep.message || '备份文件里没有主密钥，请把主密钥文件单独保存在安全的地方。')}</p></div>` : ''}
    <div class="backup-grid">
      <div class="backup-card">
        <h3>① 备份数据</h3>
        <p class="muted">把当前所有数据保存成一个文件。文件里有 ${counts.length} 类数据，共 <strong>${total}</strong> 条记录。</p>
        <ul class="backup-counts">${counts.map(row => `<li><span>${esc(row.label || row.table)}</span><strong>${row.count || 0}</strong></li>`).join('')}</ul>
        <div class="toolbar">
          <button id="dataExport">下载备份文件</button>
        </div>
        <p class="muted small">建议保存在网盘或另一台电脑上。文件名带下载时间，不会覆盖之前的备份。备份内含 SHA-256 校验和，恢复时会自动校验完整性。</p>
        <div class="toolbar">
          <input id="exportPassword" type="password" minlength="8" placeholder="备份密码（至少 8 位）" autocomplete="new-password">
          <button id="dataExportEncrypted" class="secondary">下载加密备份</button>
        </div>
        <p class="muted small">加密备份保存为 .mrbak，需要用同一密码才能恢复；请妥善保管密码，忘记后无法找回。</p>
      </div>
      <div class="backup-card">
        <h3>② 恢复数据</h3>
        <p class="muted">选择之前下载的备份文件，把数据还原回去。</p>
        <div class="restore-mode">
          <label class="radio"><input type="radio" name="restoreMode" value="replace" checked><span><strong>覆盖恢复</strong><em>先清空现有数据，再写入备份里的内容。适合换电脑、重装或数据被改乱。</em></span></label>
          <label class="radio"><input type="radio" name="restoreMode" value="merge"><span><strong>合并恢复</strong><em>保留现有数据，只补上备份里没有的记录。适合把旧备份里的设备补进来。</em></span></label>
        </div>
        <div id="dataDrop" class="restore-drop">
          <div class="toolbar">
            <button id="dataImport">选择备份文件并恢复</button>
          </div>
          <p class="muted small">也可以把备份文件直接拖到这里。</p>
        </div>
        <p class="muted small">支持明文 .json 和加密 .mrbak 备份。覆盖恢复前，系统会自动把当前数据另存一份（仅本机管理员可读），放在服务器数据库旁边的 backups 目录，选错文件也能找回。覆盖恢复需要输入确认词“${esc((dataState && dataState.restore_confirm) || '清空并恢复')}”。</p>
      </div>
    </div>
    ${safety.length ? `<div class="safety-list">
      <h3>覆盖恢复前自动保存的副本</h3>
      <p class="muted small">最近 ${safety.length} 份，最新的在前。恢复错了可以下载回来重新恢复。</p>
      <div class="table-wrap"><table><thead><tr><th>保存时间</th><th>大小</th><th>操作</th></tr></thead><tbody>
      ${safety.map(item => `<tr><td>${esc(item.created_at)}</td><td>${formatBytes(item.size)}</td><td><button class="secondary safetyDownload" data-name="${esc(item.name)}">下载</button></td></tr>`).join('')}
      </tbody></table></div>
    </div>` : ''}
  </section>`;
}

// wireDataPanel attaches the buttons of the panel. It is called after the
// settings page has been drawn.
function wireDataPanel(onRestored) {
  // The server names the file after the moment of the backup, so the name
  // carries the date instead of a fixed "backup.json".
  const exportButton = document.querySelector('#dataExport');
  if (exportButton) exportButton.onclick = () => download('/backup');

  const encryptedButton = document.querySelector('#dataExportEncrypted');
  if (encryptedButton) encryptedButton.onclick = () => exportEncryptedBackup();

  const importButton = document.querySelector('#dataImport');
  if (importButton) importButton.onclick = event => { event.stopPropagation(); pickBackupFile(onRestored); };

  const drop = document.querySelector('#dataDrop');
  if (drop) {
    const highlight = on => drop.classList.toggle('dragging', on);
    drop.addEventListener('dragenter', event => { event.preventDefault(); highlight(true); });
    drop.addEventListener('dragover', event => { event.preventDefault(); highlight(true); });
    drop.addEventListener('dragleave', event => { if (!drop.contains(event.relatedTarget)) highlight(false); });
    drop.addEventListener('drop', event => {
      event.preventDefault();
      highlight(false);
      const file = event.dataTransfer?.files?.[0];
      if (file) handleBackupFile(file, onRestored);
      else toast('没有检测到备份文件，请重新选择。','error');
    });
  }

  document.querySelectorAll('.safetyDownload').forEach(button => {
    button.onclick = () => download('/backup/safety/' + encodeURIComponent(button.dataset.name), button.dataset.name);
  });
}

// isEncryptedBackup recognises the binary header of an encrypted export
// without loading the whole file into memory.
async function isEncryptedBackup(file) {
  const head = new Uint8Array(await file.slice(0, 7).arrayBuffer());
  return head.length === 7 && String.fromCharCode(...head) === 'MRBAK1\n';
}

// askBackupPassword collects the password of an encrypted file in a proper
// modal dialog. It resolves to null when cancelled.
function askBackupPassword() {
  return new Promise(resolve => {
    const wrap = document.createElement('div');
    wrap.className = 'modal-backdrop';
    wrap.innerHTML = `<section class="modal"><h2>输入备份密码</h2>
      <form class="form"><label>备份密码<input name="password" type="password" autocomplete="off" autofocus required></label>
      <p class="muted small">请输入导出这个加密备份时设置的密码，忘记后无法找回。</p>
      <div class="actions"><button type="button" class="secondary cancel">取消</button><button>继续</button></div></form></section>`;
    let done = false;
    const finish = value => { if (done) return; done = true; wrap.remove(); resolve(value); };
    wrap._onClose = () => finish(null);
    document.body.append(wrap);
    wrap.querySelector('.cancel').onclick = () => finish(null);
    wrap.querySelector('form').onsubmit = e => {
      e.preventDefault();
      const value = wrap.querySelector('input').value;
      if (!value) { toast('请输入备份密码','error'); return; }
      finish(value);
    };
  });
}

// inspectBackup asks the server to decrypt the header of an encrypted file
// and return its metadata, so the confirmation can still show what it holds.
async function inspectBackupFile(file, password) {
  const body = new FormData();
  body.append('file', file);
  body.append('password', password);
  const res = await fetch('/api/backup/inspect', { method: 'POST', headers: { 'X-CSRF-Token': state.csrf }, body });
  const out = await res.json().catch(() => ({}));
  if (!res.ok) throw Error(out.error?.message || '无法读取加密备份，请检查密码');
  return out.data || {};
}

// exportEncryptedBackup posts the password and saves the returned binary.
async function exportEncryptedBackup() {
  const input = document.querySelector('#exportPassword');
  const password = input ? input.value : '';
  if (password.trim().length < 8) {
    toast('请先填写至少 8 位的备份密码','error');
    input?.focus();
    return;
  }
  try {
    const res = await fetch('/api/backup/export', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': state.csrf },
      body: JSON.stringify({ password }),
    });
    if (!res.ok) {
      let message = '加密备份失败：' + res.status;
      if ((res.headers.get('content-type') || '').includes('json')) {
        try { const out = await res.json(); message = out.error?.message || message; } catch {}
      }
      throw Error(message);
    }
    const blob = await res.blob();
    const disposition = res.headers.get('Content-Disposition') || '';
    const utfName = /filename\*=UTF-8''([^;]+)/i.exec(disposition);
    const plainName = /filename="?([^";]+)"?/i.exec(disposition);
    let suggested = '';
    try { suggested = utfName ? decodeURIComponent(utfName[1]) : (plainName ? plainName[1] : ''); } catch {}
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = suggested || 'maintenance-backup.mrbak';
    document.body.append(a);
    a.click();
    a.remove();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
    if (input) input.value = '';
    toast('加密备份已生成，正在下载','success');
  } catch (e) {
    toast(e.message, 'error');
  }
}

// pickBackupFile asks for a file, shows what it holds and only then restores
// it. The confirmation is the part that matters: a restore replaces the
// data, so the person has to see what they picked before it happens.
function pickBackupFile(onRestored) {
  const input = document.createElement('input');
  input.type = 'file';
  input.accept = '.json,.mrbak,application/json,application/octet-stream';
  input.onchange = () => {
    const file = input.files[0];
    if (file) handleBackupFile(file, onRestored);
  };
  input.click();
}

// handleBackupFile inspects a chosen or dropped file, asks for its password
// when needed and confirms before anything is written.
async function handleBackupFile(file, onRestored) {
  let encrypted = false;
  let password = '';
  let meta = null;
  try {
    encrypted = await isEncryptedBackup(file);
    if (encrypted) {
      password = await askBackupPassword();
      if (password === null) return;
      const inspected = await inspectBackupFile(file, password);
      meta = inspected.source;
    } else {
      let parsed;
      try {
        parsed = JSON.parse(await file.text());
      } catch (e) {
        toast('这个文件不是有效的备份文件，可能没有下载完整。','error');
        return;
      }
      meta = parsed && parsed.meta;
    }
  } catch (e) {
    toast(e.message || '无法读取备份文件，请检查密码或文件是否完整','error');
    return;
  }
  if (!meta || meta.format !== 'maintenance-reminder-backup') {
    toast('这个文件不是本系统导出的备份文件，请选择文件名以“维保备份”开头的文件。','error');
    return;
  }
  const mode = document.querySelector('input[name=restoreMode]:checked')?.value || 'replace';
  const phrase = (dataState && dataState.restore_confirm) || '清空并恢复';
  const confirmation = await confirmRestore(file, meta, mode, encrypted, phrase);
  if (!confirmation) return;
  await runRestore(file, mode, onRestored, password, mode === 'replace' ? confirmation : '');
}

// confirmRestore describes the file in words and asks for a confirmation.
// Merge only needs a click; replace wipes current data, so the operator has
// to type the exact phrase before the button becomes available.
async function confirmRestore(file, meta, mode, encrypted = false, phrase = '清空并恢复') {
  const counts = meta.counts || {};
  const lines = Object.entries(counts).map(([table, n]) => `  ${BACKUP_LABELS[table] || table}：${n}`).join('\n');
  const head = mode === 'replace'
    ? '⚠️ 覆盖恢复会清空现有数据，然后写入这个备份里的内容。'
    : '合并恢复会保留现有数据，只补上备份里缺少的记录。';
  const escLine = text => esc(text).replace(/\n/g, '<br>');
  const summary = `<p>${escLine(`备份文件：${file.name}`)}${encrypted ? ' <span class="badge">已加密</span>' : ''}</p><p>${escLine(`备份时间：${meta.created_at || '未知'}\n由账号：${meta.created_by || '未知'} 导出`)}</p><p>${escLine(`文件内容：\n${lines}`)}</p><p class="confirm-warning">${escLine(head)}</p>`;
  if (mode !== 'replace') {
    return await confirmDialog({ title: '确认合并恢复', html: `${summary}<p>确定继续吗？</p>`, confirmText: '继续合并恢复' });
  }
  return await askRestorePhrase(summary, phrase);
}

// askRestorePhrase is the second guard for the destructive replace mode.
function askRestorePhrase(summary, phrase) {
  return new Promise(resolve => {
    const wrap = document.createElement('div');
    wrap.className = 'modal-backdrop confirm-backdrop';
    wrap.innerHTML = `<section class="modal confirm-modal" role="alertdialog" aria-modal="true" aria-labelledby="replaceTitle">
      <h2 id="replaceTitle">确认覆盖恢复</h2>
      <div class="confirm-message">${summary}</div>
      <label class="confirm-phrase">请输入确认词“<strong>${esc(phrase)}</strong>”以继续
        <input name="confirm_phrase" autocomplete="off" placeholder="${esc(phrase)}">
      </label>
      <div class="actions confirm-actions">
        <button type="button" class="secondary confirm-cancel">取消</button>
        <button type="button" class="danger confirm-ok" disabled>确认清空并恢复</button>
      </div>
    </section>`;
    let done = false;
    const finish = value => { if (done) return; done = true; wrap.remove(); resolve(value); };
    wrap._onClose = () => finish(null);
    document.body.append(wrap);
    const input = wrap.querySelector('input');
    const okBtn = wrap.querySelector('.confirm-ok');
    input.oninput = () => { okBtn.disabled = input.value.trim() !== phrase; };
    wrap.querySelector('.confirm-cancel').onclick = () => finish(null);
    okBtn.onclick = () => { if (input.value.trim() === phrase) finish(phrase); };
    wrap.addEventListener('mousedown', e => { if (e.target === wrap) finish(null); });
    setTimeout(() => input.focus(), 0);
  });
}

const BACKUP_LABELS = {
  push_tokens: '推送令牌',
  users: '账号',
  projects: '项目',
  devices: '设备',
  device_maintenance_costs: '设备维保金额',
  renewal_followups: '续保跟进记录',
  strategies: '通知策略',
  device_strategies: '设备与策略关联',
  push_templates: '推送模板',
  settings: '系统设置',
};

// runRestore uploads the file and reports what came back.
async function runRestore(file, mode, onRestored, password = '', confirm = '') {
  const body = new FormData();
  body.append('file', file);
  body.append('mode', mode);
  if (password) body.append('password', password);
  if (confirm) body.append('confirm', confirm);
  const button = document.querySelector('#dataImport');
  const label = button ? button.textContent : '';
  if (button) {
    button.disabled = true;
    button.textContent = '正在恢复，请稍候…';
  }
  try {
    const res = await fetch('/api/backup/restore', { method: 'POST', headers: { 'X-CSRF-Token': state.csrf }, body });
    const out = await res.json();
    if (!res.ok) throw Error(out.error?.message || '恢复失败');
    const restored = out.data.restored || {};
    const lines = Object.entries(restored).map(([table, n]) => `  ${BACKUP_LABELS[table] || table}：${n} 条`).join('\n');
    toast(`恢复完成：${lines.replace(/\n/g,'；')}${out.data.safety_backup ? `；恢复前的数据已另存为 ${out.data.safety_backup}` : ''}；请刷新页面查看最新数据。`,'success',{duration:9000});
    if (onRestored) onRestored();
  } catch (e) {
    toast(e.message,'error');
  } finally {
    if (button) {
      button.disabled = false;
      button.textContent = label;
    }
  }
}
