// The notification page. Strategies and templates are two tabs: a strategy
// decides when a message goes out and which template it sends, a template
// holds the words. Both tabs stay in the DOM so switching keeps the search,
// expanded previews and scroll position of the other tab.

// The visual choices of a cron trigger, so a schedule can be picked without
// writing the expression.
const CRON_PRESETS = [
  {expr:'0 9 * * *', label:'每天 09:00'},
  {expr:'0 9 1 * *', label:'每月 1 日 09:00'},
  {expr:'0 9 * * 1', label:'每周一 09:00'},
  {expr:'0 9,18 * * *', label:'每天 09:00 与 18:00'},
  {expr:'0 9 * * 1-5', label:'工作日 09:00'},
  {expr:'@hourly', label:'每小时整点'},
  {expr:'*/30 * * * *', label:'每 30 分钟'},
];

const KIND_LABELS={milestone:'到期提醒',monthly:'月度汇总',cycle:'周期循环'};
const KIND_DESC={milestone:'到期提醒：设备进入档位窗口时汇总提醒',monthly:'月度汇总：按范围汇总即将到期与已过期设备',cycle:'周期循环：到期前按间隔重复提醒'};
const FORMAT_LABELS={markdown:'Markdown',html:'HTML',txt:'纯文本'};
const PUSH_STATUS_LABELS={sent:'已发送',failed:'失败',pending:'待发送',sending:'发送中'};

function kindLabel(k){return KIND_LABELS[k]||k||'未知类型'}
function formatLabelSafe(f){return FORMAT_LABELS[f]||f||'Markdown'}
function pushStatusLabel(s){return PUSH_STATUS_LABELS[s]||s||'未知'}

// The plain words of a trigger, for the card of a strategy. A monthly
// strategy without an expression is one of the earlier releases: it fires
// on the first check of its day, so the card says so instead of inventing
// a time.
function triggerText(x){
  if(x.cron_expr){
    const d=x.cron_describe||x.cron_expr;
    return '定时推送：'+d;
  }
  if(x.type==='milestone')return '设备进入 '+x.offsets.join('、')+' 天窗口时推送';
  if(x.type==='monthly')return `每月 ${x.monthly_day} 日当天首次检查时推送`;
  return `到期前 ${x.cycle_threshold} 天起，每 ${x.cycle_interval} 天提醒一次`;
}

function notificationFormatTime(value){
  if(!value)return '';
  return String(value).replace('T',' ').replace(/\.\d+$/,'').replace(/Z$/,'');
}

function strategyPayload(x, overrides={}){
  return {
    name:x.name, type:x.type, enabled:x.enabled, sort_order:x.sort_order??0,
    offsets:x.offsets||[90,60,30,7,0], monthly_day:x.monthly_day||1,
    horizon_days:x.horizon_days||90, cycle_threshold:x.cycle_threshold||30,
    cycle_interval:x.cycle_interval||7, template:x.template||'',
    title_template:x.title_template||'', item_template:x.item_template||'',
    recipients:x.recipients||[], token_id:x.token_id||0, format:x.format||'markdown',
    cron_expr:x.cron_expr||'', template_id:x.template_id||0,
    ...overrides,
  };
}

function duplicateMinuteGroups(xs){
  const groups={};
  for(const x of xs){
    if(!x.enabled)continue;
    const at=x.next_fire||((x.next_fires&&x.next_fires[0])||'');
    if(!at)continue;
    (groups[at]=groups[at]||[]).push(x);
  }
  return Object.entries(groups).filter(([,list])=>list.length>1).map(([at,list])=>({at,list}));
}

function statusBadge(x){
  return `<span class="badge status-badge ${x.enabled?'ok':'off'}" aria-label="状态：${x.enabled?'启用':'停用'}"><span aria-hidden="true">${x.enabled?'●':'○'}</span> ${x.enabled?'启用':'停用'}</span>`;
}

function lastPushText(x){
  const p=x.last_push;
  if(!p)return '暂无推送记录';
  return `${pushStatusLabel(p.status)}${p.trigger?' · '+p.trigger:''}${p.at?' · '+notificationFormatTime(p.at):''}${p.recipient?' · 接收 '+p.recipient:''}${p.last_error?' · '+p.last_error:''}`;
}

// strategies() is the notification page: a tab bar and both panels. The
// active tab is remembered across reloads so saving a strategy in the
// template tab does not jump back to the other tab.
async function strategies(){
  const page=document.querySelector('.page')||app;
  page.innerHTML='<div class="loading" role="status">正在加载通知策略与模板…</div>';
  const admin=state.user&&state.user.role==='admin';
  let xs,ts,tokens=[],users=[];
  try{
    const [xsRes,tsRes,tkRes,usersRes]=await Promise.all([
      api('/strategies'),api('/push-templates'),
      admin?api('/push-tokens').catch(()=>({data:[]})):Promise.resolve({data:[]}),
      admin?api('/users').catch(()=>({data:[]})):Promise.resolve({data:[]}),
    ]);
    xs=xsRes.data||[];ts=tsRes.data||[];tokens=tkRes.data||[];users=usersRes.data||[];
  }catch(e){
    if(e.status===401)return;
    page.innerHTML=`<div class="error" role="alert">加载通知页面失败：${esc(e.message)} <button class="secondary retry-render">重试</button></div>`;
    page.querySelector('.retry-render')?.addEventListener('click',()=>render());
    return;
  }
  const tokenName=id=>{
    if(!id)return '默认推送渠道';
    const t=tokens.find(t=>Number(t.id)===Number(id));
    return t?t.name:'所选令牌不可用';
  };
  const groups=duplicateMinuteGroups(xs);
  const activeTab=state.notificationTab==='templates'?'templates':'strategies';

  const duplicateBanner=groups.length?`<div class="notice notice-warn" role="alert"><strong>注意重复推送：</strong>${groups.map(g=>`同一分钟 <b>${esc(g.at)}</b> 将触发 ${g.list.length} 条启用策略：${g.list.map(s=>esc(s.name)).join('、')}`).join('；')}。建议错开时间或停用重复策略。</div>`:'';

  const strategyCards=xs.length?xs.map(x=>{
    const refs=x.template_id?`模板：${esc(x.template_name||'未知模板')}（${formatLabelSafe(x.format)} · ${kindLabel(x.type)}）`:'策略自带模板（'+formatLabelSafe(x.format)+' · '+kindLabel(x.type)+'）';
    const recipients=x.resolved_recipients&&x.resolved_recipients.length?x.resolved_recipients.join('、'):'全部启用账号';
    const previewOpen=!!state.strategyPreviewOpen[x.id];
    const openNext=(x.next_fires&&x.next_fires.length>1)?`<ul class="next-fires-list">${x.next_fires.map(f=>`<li>${esc(f)}</li>`).join('')}</ul>`:'';
    return `<article class="panel strategy-card" data-id="${x.id}" aria-labelledby="strategyName${x.id}">
      <div class="strategy-head">
        <div class="strategy-title">
          <b id="strategyName${x.id}">${esc(x.name)}</b>
          ${statusBadge(x)}
          <span class="badge ${x.builtin?'plain-badge':'custom-badge'}">${x.builtin?'内置':'自定义'}</span>
        </div>
        ${admin?`<div class="strategy-switch">
          <label class="switch-inline" title="${x.enabled?'停用策略':'启用策略'}">
            <span class="sr-only">${x.enabled?'停用':'启用'}策略 ${esc(x.name)}</span>
            <input type="checkbox" class="strategy-toggle" role="switch" data-id="${x.id}" aria-checked="${x.enabled?'true':'false'}" ${x.enabled?'checked':''}>
            <span class="switch-track" aria-hidden="true"></span>
            <span class="switch-text">${x.enabled?'已启用':'已停用'}</span>
          </label>
        </div>`:''}
      </div>
      <dl class="strategy-meta">
        <div><dt>什么时候推</dt><dd>${esc(triggerText(x))}</dd></div>
        <div><dt>下次推送时间</dt><dd>${x.next_fire?`<b>${esc(x.next_fire)}</b>${openNext}`:(x.cron_expr?'暂无':'周期触发，无固定时间')}</dd></div>
        <div><dt>推什么内容</dt><dd>${refs}</dd></div>
        <div><dt>发给谁</dt><dd>${esc(recipients)}</dd></div>
        <div><dt>推送渠道</dt><dd>${esc(tokenName(x.token_id))}${x.token_name?' · '+esc(x.token_name):''}</dd></div>
        <div><dt>最近推送结果</dt><dd>${esc(lastPushText(x))}</dd></div>
      </dl>
      ${x.token_issue?`<div class="inline-warning" role="alert"><span>⚠ ${esc(x.token_issue)}</span>${admin?'<button type="button" class="link-btn goto-settings">前往系统设置</button>':''}</div>`:''}
      ${x.recipient_issue?`<div class="inline-warning" role="alert"><span>⚠ ${esc(x.recipient_issue)}</span>${admin?`<button type="button" class="link-btn edit-strategy" data-id="${x.id}">编辑接收人</button>`:''}</div>`:''}
      <details class="strategy-preview-details" data-id="${x.id}" ${previewOpen?'open':''}>
        <summary>消息预览（点击${previewOpen?'收起':'展开'}）</summary>
        <div class="preview-box preview-html strategy-preview">${x.preview||'<span class="muted">暂无预览</span>'}</div>
      </details>
      ${admin?`<div class="row-actions strategy-actions">
        <button type="button" class="secondary edit-strategy" data-id="${x.id}">编辑</button>
        <button type="button" class="secondary test-strategy" data-id="${x.id}">测试推送</button>
        <button type="button" class="secondary records-strategy" data-id="${x.id}">查看推送记录</button>
        ${x.builtin?`<button type="button" class="secondary reset-strategy" data-id="${x.id}">重置为默认</button>`:''}
        <button type="button" class="danger del-strategy" data-id="${x.id}">删除</button>
      </div>`:`<div class="row-actions strategy-actions"><button type="button" class="secondary records-strategy" data-id="${x.id}">查看推送记录</button></div>`}
    </article>`;
  }).join(''):`<div class="empty state-box"><p>还没有通知策略。</p>${admin?'<button type="button" id="addStrategyEmpty">＋ 新增第一条策略</button>':'<p class="muted">请联系管理员创建策略。</p>'}</div>`;

  const showTemplateTools=ts.length>=5;
  const tq=state.templateQuery||{q:'',kind:'',source:''};
  const templateCards=ts.length?ts.map(t=>{
    const refNames=(t.reference_strategies||[]).map(r=>r.name);
    return `<article class="template-card" data-id="${t.id}" data-kind="${esc(t.kind)}" data-source="${t.builtin?'builtin':'custom'}" data-search="${esc([t.name,kindLabel(t.kind),formatLabelSafe(t.format),refNames.join(' ')].join(' ').toLowerCase())}">
      <div class="template-head">
        <b>${esc(t.name)}</b>
        <span class="badge ${t.builtin?'plain-badge':'custom-badge'}">${t.builtin?'内置':'自定义'}</span>
        <span class="badge type-badge">${esc(kindLabel(t.kind))}</span>
        <span class="badge format-badge">${esc(formatLabelSafe(t.format))}</span>
        <span class="badge ref-badge">被 ${t.references||0} 条策略引用</span>
        ${admin?`<span class="row-actions">
          <button type="button" class="secondary t-edit" data-id="${t.id}">编辑</button>
          <button type="button" class="secondary t-copy" data-id="${t.id}">复制</button>
          ${t.builtin?`<button type="button" class="secondary t-reset" data-id="${t.id}">重置</button>`:''}
          ${t.builtin?'':`<button type="button" class="danger t-del" data-id="${t.id}">删除</button>`}
        </span>`:''}
      </div>
      ${refNames.length?`<p class="template-refs muted small">引用策略：${esc(refNames.join('、'))}</p>`:'<p class="template-refs muted small">尚未被策略引用</p>'}
      <div class="preview-box preview-html template-preview-html" data-id="${t.id}" aria-label="${esc(t.name)} 的示例预览"><span class="muted">正在生成示例…</span></div>
    </article>`;
  }).join(''):`<div class="empty state-box"><p>还没有推送模板。</p>${admin?'<button type="button" id="addTemplateEmpty">＋ 新增第一份模板</button>':'<p class="muted">请联系管理员创建模板。</p>'}</div>`;

  shell(`<h1>通知设置</h1>
  <div class="tabs" role="tablist" aria-label="通知设置">
    <button type="button" class="tab ${activeTab==='strategies'?'active':''}" id="tab-strategies" role="tab" aria-selected="${activeTab==='strategies'?'true':'false'}" aria-controls="panel-strategies" tabindex="${activeTab==='strategies'?'0':'-1'}" data-tab="strategies">推送策略 <span class="tab-count">${xs.length}</span></button>
    <button type="button" class="tab ${activeTab==='templates'?'active':''}" id="tab-templates" role="tab" aria-selected="${activeTab==='templates'?'true':'false'}" aria-controls="panel-templates" tabindex="${activeTab==='templates'?'0':'-1'}" data-tab="templates">推送模板 <span class="tab-count">${ts.length}</span></button>
  </div>
  <section id="panel-strategies" role="tabpanel" aria-labelledby="tab-strategies" class="tab-panel" ${activeTab==='strategies'?'':'hidden'}>
    <div class="panel-head"><h2>推送策略</h2><span class="muted">一条策略＝什么时候推＋推什么内容＋发给谁</span></div>
    ${duplicateBanner}
    <div class="toolbar">
      ${admin?'<button type="button" id="addStrategy">＋ 新增策略</button>':''}
      <span class="muted">共 ${xs.length} 条策略</span>
    </div>
    <div id="rows" class="strategy-list">${strategyCards}</div>
  </section>
  <section id="panel-templates" role="tabpanel" aria-labelledby="tab-templates" class="tab-panel" ${activeTab==='templates'?'':'hidden'}>
    <div class="panel-head"><h2>推送模板</h2><span class="muted">消息的标题、正文和汇总明细行；内置模板可编辑、复制或重置，重置前会显示差异。</span></div>
    <div class="toolbar template-toolbar">
      ${admin?'<button type="button" id="addTemplate">＋ 新增模板</button>':''}
      <span class="muted">共 ${ts.length} 份模板</span>
      ${showTemplateTools?`<div class="template-filters" role="search" aria-label="筛选模板">
        <label class="field">搜索<input id="templateSearch" type="search" value="${esc(tq.q||'')}" placeholder="模板名称、类型或引用策略"></label>
        <label class="field">适用类型<select id="templateKindFilter"><option value="">全部类型</option>${Object.entries(KIND_LABELS).map(([k,l])=>`<option value="${k}" ${tq.kind===k?'selected':''}>${l}</option>`).join('')}</select></label>
        <label class="field">来源<select id="templateSourceFilter"><option value="">全部来源</option><option value="builtin" ${tq.source==='builtin'?'selected':''}>内置</option><option value="custom" ${tq.source==='custom'?'selected':''}>自定义</option></select></label>
      </div>`:''}
    </div>
    <div id="templateRows" class="template-list">${templateCards}</div>
    <div id="templateFilterEmpty" class="empty" hidden>没有符合条件的模板。<button type="button" class="secondary link-btn" id="clearTemplateFilter">清除筛选</button></div>
  </section>`);

  // Tabs: switching only toggles the panels, so state inside both is kept.
  const activateTab=name=>{
    state.notificationTab=name;
    document.querySelectorAll('.tab[role=tab]').forEach(b=>{
      const on=b.dataset.tab===name;
      b.classList.toggle('active',on);
      b.setAttribute('aria-selected',String(on));
      b.tabIndex=on?0:-1;
    });
    document.querySelectorAll('.tab-panel').forEach(p=>{p.hidden=p.id!=='panel-'+name});
  };
  document.querySelectorAll('.tab[role=tab]').forEach(b=>{
    b.onclick=()=>activateTab(b.dataset.tab);
    b.onkeydown=e=>{
      if(e.key!=='ArrowLeft'&&e.key!=='ArrowRight')return;
      e.preventDefault();
      const tabs=[...document.querySelectorAll('.tab[role=tab]')];
      const i=tabs.indexOf(b);const next=tabs[(i+(e.key==='ArrowRight'?1:tabs.length-1))%tabs.length];
      next.focus();activateTab(next.dataset.tab);
    };
  });

  // Toolbar add buttons (both normal and empty-state buttons).
  document.querySelectorAll('#addStrategy,#addStrategyEmpty').forEach(b=>b.onclick=()=>strategyEditorModal({}, {onSaved:()=>strategies()}));
  document.querySelectorAll('#addTemplate,#addTemplateEmpty').forEach(b=>b.onclick=()=>templateModal({}, {onSaved:()=>strategies()}));

  // Strategy actions.
  if(admin){
    document.querySelectorAll('.edit-strategy').forEach(b=>b.onclick=()=>strategyEditorModal(xs.find(x=>Number(x.id)===Number(b.dataset.id)),{onSaved:()=>strategies()}));
    document.querySelectorAll('.strategy-toggle').forEach(input=>input.onchange=async()=>{
      const x=xs.find(x=>Number(x.id)===Number(input.dataset.id));
      if(!x)return;
      const next=!x.enabled;
      if(!next){
        const ok=await confirmDialog({title:'停用策略',message:`停用“${x.name}”后，调度器将不再按该策略推送提醒。确定停用吗？`,confirmText:'停用',danger:true});
        if(!ok){input.checked=true;return}
      }
      input.disabled=true;
      input.setAttribute('aria-checked',String(next));
      const switchText=input.closest('.switch-inline')?.querySelector('.switch-text');
      if(switchText)switchText.textContent=next?'已启用':'已停用';
      try{
        await action('/strategies/'+x.id,'PUT',strategyPayload(x,{enabled:next}));
        toast(next?`策略“${x.name}”已启用`:`策略“${x.name}”已停用`,'success');
        strategies();
      }catch(e){
        input.disabled=false;input.checked=x.enabled;
        input.setAttribute('aria-checked',String(x.enabled));
        if(switchText)switchText.textContent=x.enabled?'已启用':'已停用';
        toast('切换状态失败：'+e.message,'error');
      }
    });
    document.querySelectorAll('.test-strategy').forEach(b=>b.onclick=()=>strategyDirectTest(xs.find(x=>Number(x.id)===Number(b.dataset.id)),b));
    document.querySelectorAll('.reset-strategy').forEach(b=>b.onclick=()=>resetStrategyModal(xs.find(x=>Number(x.id)===Number(b.dataset.id))));
    document.querySelectorAll('.del-strategy').forEach(b=>b.onclick=async()=>{
      const x=xs.find(x=>Number(x.id)===Number(b.dataset.id));
      if(!x)return;
      const ok=await confirmDialog({title:'删除策略',message:`确定删除策略“${x.name}”吗？历史推送记录会保留，但不再产生新的推送。`,confirmText:'删除策略',danger:true});
      if(!ok)return;
      try{await api('/strategies/'+x.id,{method:'DELETE'});toast('策略已删除','success');strategies()}catch(e){toast('删除失败：'+e.message,'error')}
    });
    document.querySelectorAll('.goto-settings').forEach(b=>b.onclick=()=>{state.page='settings';render()});
  }
  document.querySelectorAll('.records-strategy').forEach(b=>b.onclick=()=>strategyRecordsModal(xs.find(x=>Number(x.id)===Number(b.dataset.id))));
  document.querySelectorAll('.strategy-preview-details').forEach(d=>{
    d.addEventListener('toggle',()=>{state.strategyPreviewOpen[d.dataset.id]=d.open});
  });

  // Template actions.
  if(admin){
    document.querySelectorAll('.t-edit').forEach(b=>b.onclick=()=>templateModal(ts.find(t=>Number(t.id)===Number(b.dataset.id)),{onSaved:()=>strategies()}));
    document.querySelectorAll('.t-copy').forEach(b=>b.onclick=async()=>{
      b.disabled=true;
      try{
        const r=await action('/push-templates/'+b.dataset.id+'/copy','POST',{});
        toast(`已复制为模板“${r.data?.name||'副本'}”`,'success');
        strategies();
      }catch(e){b.disabled=false;toast('复制失败：'+e.message,'error')}
    });
    document.querySelectorAll('.t-reset').forEach(b=>b.onclick=()=>templateResetModal(ts.find(t=>Number(t.id)===Number(b.dataset.id))));
    document.querySelectorAll('.t-del').forEach(b=>b.onclick=async()=>{
      const t=ts.find(t=>Number(t.id)===Number(b.dataset.id));
      if(!t)return;
      if((t.reference_strategies||[]).length){
        await confirmDialog({title:'无法删除：模板正在被引用',html:`<p>模板“${esc(t.name)}”正被以下策略引用：</p><ul class="confirm-list">${t.reference_strategies.map(r=>`<li>${esc(r.name)}${r.enabled?'':'（已停用）'}</li>`).join('')}</ul><p class="muted">请先在这些策略中更换模板，再回来删除。</p>`,confirmText:'知道了',cancelText:'关闭'});
        return;
      }
      const ok=await confirmDialog({title:'删除模板',message:`确定删除模板“${t.name}”吗？删除后无法恢复。`,confirmText:'删除模板',danger:true});
      if(!ok)return;
      try{await api('/push-templates/'+t.id,{method:'DELETE'});toast('模板已删除','success');strategies()}catch(e){toast('删除失败：'+e.message,'error')}
    });
  }

  // Template filters (only rendered when the list is long).
  const applyTemplateFilters=()=>{
    const q=(state.templateQuery.q||'').trim().toLowerCase();
    const kind=state.templateQuery.kind||'';const source=state.templateQuery.source||'';
    let shown=0;
    document.querySelectorAll('#templateRows .template-card').forEach(card=>{
      const match=(!q||card.dataset.search.includes(q))&&(!kind||card.dataset.kind===kind)&&(!source||card.dataset.source===source);
      card.hidden=!match;if(match)shown++;
    });
    const empty=document.querySelector('#templateFilterEmpty');
    if(empty)empty.hidden=shown>0||!ts.length;
  };
  const search=document.querySelector('#templateSearch');
  if(search){
    const bind=()=>{state.templateQuery={q:search.value,kind:document.querySelector('#templateKindFilter')?.value||'',source:document.querySelector('#templateSourceFilter')?.value||''};applyTemplateFilters()};
    search.oninput=bind;
    document.querySelector('#templateKindFilter').onchange=bind;
    document.querySelector('#templateSourceFilter').onchange=bind;
    document.querySelector('#clearTemplateFilter').onclick=()=>{
      state.templateQuery={q:'',kind:'',source:''};search.value='';
      document.querySelector('#templateKindFilter').value='';
      document.querySelector('#templateSourceFilter').value='';applyTemplateFilters();search.focus();
    };
    applyTemplateFilters();
  }

  // Sample preview of every template card.
  for(const t of ts){
    const box=document.querySelector(`.template-preview-html[data-id="${t.id}"]`);
    if(!box)continue;
    try{
      const r=await api('/preview/strategy',{method:'POST',body:JSON.stringify({kind:t.kind,mode:'sample',title:t.title_template,content:t.body_template,item:t.item_template,format:t.format})});
      const d=r.data;
      box.innerHTML=(d.title?`<div class="preview-title">${esc(d.title)}</div>`:'')+`<div class="preview-content preview-html">${d.html||esc(d.content||'')}</div>`+((d.item&&t.kind==='monthly')?`<div class="preview-label">明细行示例</div><pre class="preview-content">${esc(d.item)}</pre>`:'');
      attachPreviewExpand(box);
    }catch(e){
      box.innerHTML='<span class="muted">示例渲染失败</span>';
    }
  }
}

// attachPreviewExpand adds an expand/collapse button when the preview is
// taller than its clamp, so long messages stay readable but never push the
// page or dialog out of shape.
function attachPreviewExpand(box, btn){
  const check=()=>{
    const long=box.scrollHeight>box.clientHeight+4;
    if(btn){btn.hidden=!long&&!box.classList.contains('expanded');return}
    if(!long)return;
    if(box.dataset.expandAdded)return;
    box.dataset.expandAdded='1';
    box.classList.add('preview-clamp');
    const wrap=document.createElement('div');wrap.className='preview-expand-row';
    const b=document.createElement('button');b.type='button';b.className='secondary link-btn preview-expand';b.textContent='展开全部';b.setAttribute('aria-expanded','false');
    b.onclick=()=>{
      const open=!box.classList.contains('expanded');
      box.classList.toggle('expanded',open);
      b.textContent=open?'收起':'展开全部';
      b.setAttribute('aria-expanded',String(open));
    };
    wrap.append(b);box.insertAdjacentElement('afterend',wrap);
  };
  setTimeout(check,0);
}

// resetStrategyModal shows what a reset restores before anything changes.
async function resetStrategyModal(x){
  if(!x)return;
  let target=null;
  try{target=(await api('/strategies/'+x.id+'/reset-preview')).data.defaults}catch(e){toast('读取重置内容失败：'+e.message,'error');return}
  const rows=[
    ['策略名称',target.name],['启用状态',target.enabled?'启用':'停用'],
    ['推送时间',target.cron_expr||'周期循环提醒（无固定 Cron）'],
    ['关联模板',target.template_name?(target.template_name+'（ID '+target.template_id+'）'):'不关联模板（使用策略自带内容）'],
    ['提醒档位',(target.offsets||[]).join('、')+' 天'],['每月日期',target.monthly_day+' 日'],
    ['汇总范围',target.horizon_days+' 天'],['周期循环',`到期前 ${target.cycle_threshold} 天起，每 ${target.cycle_interval} 天`],
    ['接收人','全部启用账号（清空自定义接收人）'],['推送渠道','默认推送渠道'],
  ];
  const ok=await confirmDialog({
    title:'重置内置策略',
    html:`<p>将把策略“${esc(x.name)}”恢复为程序默认设置，当前自定义修改会被覆盖：</p><ul class="confirm-list reset-list">${rows.map(([k,v])=>`<li><span>${esc(k)}</span><b>${esc(v)}</b></li>`).join('')}</ul>`,
    confirmText:'恢复默认设置',danger:true,
  });
  if(!ok)return;
  try{await action('/strategies/'+x.id+'/reset','POST',{});toast('已恢复默认设置','success');strategies()}catch(e){toast('重置失败：'+e.message,'error')}
}

// The weekdays of a cron expression, Sunday first, the way cron numbers
// them.
const WEEKDAYS=[[0,'周日'],[1,'周一'],[2,'周二'],[3,'周三'],[4,'周四'],[5,'周五'],[6,'周六']];

// humanSchedule describes the visual controls immediately, before the
// server returns the calculated next fire time.
function humanSchedule(mode,form){
  const hour=String(Number(formValue(form,'daily_hour')??formValue(form,'weekly_hour')??formValue(form,'monthly_hour')??0)).padStart(2,'0');
  const minute=String(Number(formValue(form,'daily_min')??formValue(form,'weekly_min')??formValue(form,'monthly_min')??0)).padStart(2,'0');
  if(mode==='daily')return `每天 ${hour}:${minute}`;
  if(mode==='weekly'){
    const day=Number(formValue(form,'weekly_day'));
    return `每${WEEKDAYS.find(([n])=>n===day)?.[1]||'周一'} ${hour}:${minute}`;
  }
  if(mode==='monthly')return `每月 ${Number(formValue(form,'monthly_day2'))||1} 日 ${hour}:${minute}`;
  return '';
}

// parseCronToUI takes an expression apart into the visual fields. The
// common single-value forms come back as daily, weekly or monthly; a
// schedule the controls cannot express comes back as custom, with the
// expression shown as it is.
function parseCronToUI(expr){
  const fields=(expr||'').trim().split(/\s+/);
  if(fields.length!==5)return{mode:'custom',expr:expr||''};
  const[m,h,d,mo,w]=fields;
  const single=v=>!/[*\/,-]/.test(v);
  if(mo==='*'&&d==='*'&&w==='*'&&single(m)&&single(h))return{mode:'daily',minute:m,hour:h};
  if(mo==='*'&&d==='*'&&single(m)&&single(h)&&single(w))return{mode:'weekly',minute:m,hour:h,weekday:Number(w)%7};
  if(mo==='*'&&w==='*'&&single(m)&&single(h)&&single(d))return{mode:'monthly',minute:m,hour:h,day:Number(d)};
  return{mode:'custom',expr:expr};
}

// hourOptions / minuteOptions are the choices of the visual time pickers.
// Two plain selects keep the value always present — a native time input
// loses half-typed values when the form is submitted too early, which is
// how a schedule could be saved with the old time.
const hourOptions=()=>Array.from({length:24},(_,h)=>`<option value="${h}" >${String(h).padStart(2,'0')} 点</option>`).join('');
const minuteOptions=()=>Array.from({length:60},(_,m)=>`<option value="${m}">${String(m).padStart(2,'0')} 分</option>`).join('');
const picked=(list,v)=>list.replace(/value="(\d+)"/g,(m,num)=>`value="${num}" ${Number(v)===Number(num)?'selected':''}`);

// formValue reads a control explicitly through its value, whether the
// caller passes the form itself or its elements collection.
function formValue(formOrElements,name){
  const collection=formOrElements?.elements||formOrElements;
  const field=collection?.namedItem?.(name)||collection?.[name]||formOrElements?.[name];
  return field&&typeof field==='object'&&'value' in field?field.value:field;
}

// uiToCron accepts either a form.elements collection or a plain object.
// Form controls must be read through .value; converting a select element
// itself to a number silently yielded 00:00 for every selected time.
function uiToCron(mode,formOrValues){
  const value=name=>formValue(formOrValues,name);
  const numeric=(name,fallback=0)=>{
    const n=Number(value(name));
    return Number.isFinite(n)?n:fallback;
  };
  if(mode==='daily')return `${numeric('daily_min')} ${numeric('daily_hour')} * * *`;
  if(mode==='weekly')return `${numeric('weekly_min')} ${numeric('weekly_hour')} * * ${numeric('weekly_day',1)}`;
  if(mode==='monthly')return `${numeric('monthly_min')} ${numeric('monthly_hour')} ${Math.min(Math.max(numeric('monthly_day2',1),1),28)} * *`;
  return String(value('cron_expr')||'');
}

// initialTriggerMode decides which visual mode a strategy opens with.
// Every strategy opens in the same builder. A new strategy starts on a
// concrete monthly schedule (day 1 at 09:00), and a strategy stored by an
// older release without an expression opens the same way instead of
// falling back to a silent first-scan-of-the-day trigger. Only a cycle
// strategy without an expression keeps its interval trigger.
function initialTriggerMode(x){
  if((x.cron_expr||'').trim())return parseCronToUI(x.cron_expr.trim()).mode;
  if(x.id&&x.type==='cycle')return'cycle';
  return'monthly';
}

// strategyEditorModal opens the four-section editor: basic info, schedule,
// content and advanced options. The step navigation jumps to a section; the
// footer stays fixed while the body scrolls. Unsaved changes are confirmed
// before closing, and saving disables the button and shows progress.
async function strategyEditorModal(x={},opts={}){
  let templates=[],tokens=[],users=[];
  try{
    const [tRes,tkRes,uRes]=await Promise.all([api('/push-templates'),api('/push-tokens').catch(()=>({data:[]})),api('/users').catch(()=>({data:[]}))]);
    templates=tRes.data||[];tokens=tkRes.data||[];users=uRes.data||[];
  }catch(e){toast('读取模板或令牌失败：'+e.message,'error');return}
  const type=x.type||'milestone';
  const kindLabelShort=k=>kindLabel(k);
  const templateGroups=['milestone','monthly','cycle'].map(k=>({label:kindLabelShort(k),items:templates.filter(t=>t.kind===k)})).filter(g=>g.items.length);
  const defaultTemplate=templates.find(t=>x.template_id&&Number(t.id)===Number(x.template_id))||templates.find(t=>t.kind===type)||templates[0];
  let selectedTemplateId=defaultTemplate?Number(defaultTemplate.id):0;
  const templateOptionsHTML=sel=>templateGroups.map(g=>`<optgroup label="${esc(g.label)}">${g.items.map(t=>`<option value="${t.id}" ${Number(sel)===Number(t.id)?'selected':''}>${esc(t.name)}（${kindLabel(t.kind)} · ${formatLabelSafe(t.format)}）</option>`).join('')}</optgroup>`).join('');
  const mode0=initialTriggerMode(x);
  const parsed=parseCronToUI((x.cron_expr||'').trim());
  const offsets0=(x.offsets&&x.offsets.length)?x.offsets.join(','):'90,60,30,7,0';
  const activeUsers=users.filter(u=>u.active).map(u=>u.username);
  const modeOptions=[
    ['monthly','每月定时推送'],
    ['weekly','每周定时推送'],
    ['daily','每天定时推送'],
    ['custom','自定义计划（Cron 表达式）'],
    ['cycle','周期循环提醒'],
  ];
  const wrap=document.createElement('div');
  wrap.className='modal-backdrop';
  wrap.innerHTML=`<section class="modal modal-wide modal-sticky strategy-modal" aria-labelledby="strategyModalTitle">
    <div class="modal-head">
      <div><h2 id="strategyModalTitle">${x.id?'编辑策略':'新增策略'}</h2>${x.builtin?'<span class="badge plain-badge">内置策略 · 可重置为默认</span>':'<span class="badge custom-badge">自定义策略</span>'}</div>
      <button type="button" class="icon-btn modal-x" aria-label="关闭策略编辑弹窗">×</button>
    </div>
    <nav class="editor-steps" aria-label="策略编辑步骤">
      <button type="button" class="step-link active" data-step-target="sec-basic">① 基础信息</button>
      <button type="button" class="step-link" data-step-target="sec-schedule">② 什么时候推</button>
      <button type="button" class="step-link" data-step-target="sec-content">③ 推什么内容</button>
      <button type="button" class="step-link" data-step-target="sec-advanced">④ 高级选项</button>
    </nav>
    <form class="strategy-form" id="strategyForm" novalidate>
      <div class="modal-body" id="strategyModalBody">
        <div class="form-grid">
          <section class="editor-section span-2" id="sec-basic" data-step="basic">
            <div class="section-head"><div><h3>① 基础信息</h3><p class="muted">策略名称和启用状态；停用后不会触发新的推送。</p></div></div>
            <div class="section-grid">
              <label>策略名称<span class="req" aria-hidden="true">*</span><input name="name" required maxlength="100" value="${esc(x.name||'')}" aria-describedby="nameError" autocomplete="off"><span class="field-error" id="nameError" role="alert" hidden></span></label>
              <div class="switch-field"><span class="field-label">启用状态</span><label class="switch-inline">
                <input type="checkbox" name="enabled" role="switch" ${x.enabled!==false?'checked':''} aria-checked="${x.enabled!==false?'true':'false'}">
                <span class="switch-track" aria-hidden="true"></span>
                <span class="switch-text" id="enabledText">${x.enabled!==false?'启用':'停用'}</span>
              </label><span class="muted small">启用后调度器会按下方时间检查并推送。</span></div>
            </div>
          </section>

          <section class="editor-section span-2" id="sec-schedule" data-step="schedule">
            <div class="section-head"><div><h3>② 什么时候推</h3><p class="muted">选择触发方式；下次推送时间始终由服务端按当前时区计算。</p></div></div>
            <div class="section-grid">
              <label>触发方式<select name="trigger_mode">${modeOptions.map(([v,l])=>`<option value="${v}" ${mode0===v?'selected':''}>${l}</option>`).join('')}</select></label>
              <div class="timezone-box"><span class="field-label">当前时区</span><span id="timezoneLine" class="muted">正在读取时区…</span></div>
            </div>
            <div class="trigger-fields">
              <div class="tf tf-daily">
                <label>推送时间（小时与分钟）<span class="time-pair"><select name="daily_hour" aria-label="每天推送小时">${picked(hourOptions(),parsed.mode==='daily'?parsed.hour:'9')}</select><select name="daily_min" aria-label="每天推送分钟">${picked(minuteOptions(),parsed.mode==='daily'?parsed.minute:'0')}</select></span></label>
              </div>
              <div class="tf tf-weekly tf-pair">
                <label>星期<select name="weekly_day">${WEEKDAYS.map(([v,l])=>`<option value="${v}" ${(parsed.mode==='weekly'?parsed.weekday:1)===v?'selected':''}>${l}</option>`).join('')}</select></label>
                <label>推送时间<span class="time-pair"><select name="weekly_hour" aria-label="每周推送小时">${picked(hourOptions(),parsed.mode==='weekly'?parsed.hour:'9')}</select><select name="weekly_min" aria-label="每周推送分钟">${picked(minuteOptions(),parsed.mode==='weekly'?parsed.minute:'0')}</select></span></label>
              </div>
              <div class="tf tf-monthly tf-pair">
                <label>每月几号（仅支持 1–28 日）<input type="number" name="monthly_day2" min="1" max="28" step="1" value="${parsed.mode==='monthly'?parsed.day:((x.monthly_day||1))}" aria-describedby="monthlyDayHint monthlyDayError"><span class="field-error" id="monthlyDayError" role="alert" hidden></span></label>
                <label>推送时间<span class="time-pair"><select name="monthly_hour" aria-label="每月推送小时">${picked(hourOptions(),parsed.mode==='monthly'?parsed.hour:'9')}</select><select name="monthly_min" aria-label="每月推送分钟">${picked(minuteOptions(),parsed.mode==='monthly'?parsed.minute:'0')}</select></span></label>
              </div>
              <p class="muted small hint-line" id="monthlyDayHint">每月日期仅支持 1–28 日；小月（如 2 月）没有所选日期时会跳过当月，不会自动改到月末。</p>
              <div class="tf tf-custom">
                <label for="cronExpr">Cron 表达式（分 时 日 月 周）<input id="cronExpr" name="cron_expr" value="${esc(parsed.mode==='custom'?parsed.expr:'')}" placeholder="如：0 9,18 * * 1-5" autocomplete="off" spellcheck="false" aria-describedby="cronError cronExamples"></label>
                <p class="field-error cron-error" id="cronError" role="alert" hidden></p>
                <div class="cron-examples" id="cronExamples"><span class="muted small">常用示例：</span>${CRON_PRESETS.map(p=>`<button type="button" class="cron-example" data-expr="${esc(p.expr)}" title="${esc(p.expr)}">${esc(p.label)}</button>`).join('')}</div>
              </div>
              <div class="tf tf-cycle tf-pair">
                <label>到期前多少天开始提醒<input type="number" name="cycle_threshold" min="1" value="${x.cycle_threshold||30}"></label>
                <label>每隔多少天再提醒<input type="number" name="cycle_interval" min="1" value="${x.cycle_interval||7}"></label>
              </div>
            </div>
            <div class="schedule-info" aria-live="polite">
              <p class="trigger-hint" id="triggerHint" role="status"></p>
              <ul class="next-fires" id="nextFires" aria-label="未来 3 次推送时间" hidden></ul>
            </div>
          </section>

          <section class="editor-section span-2" id="sec-content" data-step="content">
            <div class="section-head"><div><h3>③ 推什么内容</h3><p class="muted">模板决定消息的布局与类型；切换模板会改变消息布局，策略类型按模板类型发送。</p></div></div>
            <div class="template-picker">
              <label>推送模板<select name="template_id" aria-describedby="templateHint">${templateOptionsHTML(selectedTemplateId)}</select></label>
              <button type="button" class="secondary" id="editSelectedTemplate">编辑此模板</button>
            </div>
            <p class="muted small" id="templateHint">触发方式决定什么时候发，模板决定发什么内容。没有合适模板时可点“编辑此模板”或到推送模板页复制一份。</p>
            <div class="notice notice-info" id="templateChangeNotice" role="status" hidden></div>
            <div class="preview-head">
              <h4>消息预览</h4>
              <span class="preview-meta muted" id="previewMeta" role="status">正在生成预览…</span>
              <button type="button" class="secondary link-btn" id="toggleStrategyPreview" aria-expanded="false" hidden>展开全部</button>
            </div>
            <div class="preview-box preview-html strategy-preview-box" id="strategyPreviewBox"><span class="muted">正在生成示例…</span></div>
          </section>

          <section class="editor-section span-2" id="sec-advanced" data-step="advanced">
            <div class="section-head"><div><h3>④ 高级选项</h3><p class="muted">接收账号、推送渠道、提醒档位和汇总范围；留空接收账号时推送给全部启用账号。</p></div></div>
            <div class="section-grid">
              <label>接收账号（逗号分隔，留空＝全部启用账号）<input name="recipients_text" value="${esc((x.recipients||[]).join(','))}" placeholder="例如：admin,zhangsan" aria-describedby="recipientsHint"><span class="muted small" id="recipientsHint"></span></label>
              <label>推送渠道<select name="token_id"><option value="0">默认推送渠道</option>${tokens.map(t=>`<option value="${t.id}" ${Number(x.token_id||0)===Number(t.id)?'selected':''}>${esc(t.name)}${t.enabled?'':'（已停用）'}${t.expires_at&&t.expires_at.slice(0,10)<new Date().toISOString().slice(0,10)?'（已过期）':''}</option>`).join('')}</select><span class="field-warning" id="tokenWarning" role="alert" hidden></span></label>
              <label>提醒档位（设备剩余多少天时进入提醒范围，逗号分隔）<input name="offsets_text" value="${esc(offsets0)}" aria-describedby="offsetsHint"><span class="muted small" id="offsetsHint">到期提醒模板按这些档位分组展示设备。</span></label>
              <label>汇总范围（未来多少天以内的设备）<input type="number" name="horizon_days" min="1" value="${x.horizon_days||90}"></label>
            </div>
          </section>
        </div>
      </div>
      <div class="modal-footer">
        <div class="footer-left">
          <span class="dirty-hint muted small" id="dirtyHint" hidden>有未保存的修改</span>
          <div class="test-result-area" id="draftTestResult" role="status" aria-live="polite"></div>
          <div class="error footer-error" id="saveError" role="alert" hidden></div>
        </div>
        <div class="footer-actions">
          <button type="button" class="secondary cancel">取消</button>
          <button type="button" class="secondary" id="draftTestBtn">测试当前内容</button>
          <button type="submit" class="save-btn" id="saveStrategyBtn">保存策略</button>
        </div>
      </div>
    </form>
  </section>`;
  document.body.append(wrap);
  const form=wrap.querySelector('#strategyForm');
  const bodyEl=wrap.querySelector('#strategyModalBody');
  const box=wrap.querySelector('#strategyPreviewBox');
  const previewMeta=wrap.querySelector('#previewMeta');
  const previewToggle=wrap.querySelector('#toggleStrategyPreview');
  const triggerHint=wrap.querySelector('#triggerHint');
  const nextFiresEl=wrap.querySelector('#nextFires');
  const timezoneLine=wrap.querySelector('#timezoneLine');
  const cronInput=wrap.querySelector('#cronExpr');
  const cronError=wrap.querySelector('#cronError');
  const nameInput=form.elements.name;
  const nameError=wrap.querySelector('#nameError');
  const monthlyDayInput=form.elements.monthly_day2;
  const monthlyDayError=wrap.querySelector('#monthlyDayError');
  const templateNotice=wrap.querySelector('#templateChangeNotice');
  const recipientsHint=wrap.querySelector('#recipientsHint');
  const tokenWarning=wrap.querySelector('#tokenWarning');
  const saveBtn=wrap.querySelector('#saveStrategyBtn');
  const saveError=wrap.querySelector('#saveError');
  let dirty=false,saving=false,closed=false;
  let previewData=null,previewSeq=0,previewTimer=null;
  let triggerSeq=0,cronCheckTimer=null,cronValid=false,cronChecking=false;
  let currentTemplateId=selectedTemplateId;
  let userEdited=false;

  // Dirty tracking: any user edit marks the dialog dirty; a changed field
  // back to its original value still counts as an unsaved edit here.
  const updateDirty=()=>{wrap.querySelector('#dirtyHint').hidden=!dirty};
  const markDirty=()=>{if(userEdited){dirty=true;updateDirty()}};
  form.addEventListener('input',()=>{userEdited=true;markDirty()});
  form.addEventListener('change',()=>{userEdited=true;markDirty()});

  const attemptClose=async()=>{
    if(saving)return;
    if(!dirty){closed=true;wrap.remove();return}
    const ok=await confirmDialog({title:'放弃未保存的修改？',message:'策略还有未保存的修改，关闭后将丢失。',confirmText:'放弃修改',danger:true});
    if(ok){closed=true;wrap.remove()}
  };
  wrap._onClose=attemptClose;
  wrap.querySelector('.modal-x').onclick=attemptClose;
  wrap.querySelector('.cancel').onclick=attemptClose;

  // Step navigation scrolls the modal body to the section and marks it.
  wrap.querySelectorAll('.step-link').forEach(btn=>{
    btn.onclick=()=>{
      bodyEl.querySelector(`#${btn.dataset.stepTarget}`)?.scrollIntoView({behavior:'smooth',block:'start'});
      wrap.querySelectorAll('.step-link').forEach(b=>b.classList.toggle('active',b===btn));
    };
  });

  // Enabled switch text.
  form.elements.enabled.onchange=()=>{
    const on=form.elements.enabled.checked;
    form.elements.enabled.setAttribute('aria-checked',String(on));
    wrap.querySelector('#enabledText').textContent=on?'启用':'停用';
  };

  // Helpers for recipients and token warnings.
  const updateRecipientsHint=()=>{
    const raw=String(form.elements.recipients_text.value||'');
    const list=raw.split(',').map(s=>s.trim()).filter(Boolean);
    if(list.length){
      const bad=list.filter(n=>!users.some(u=>u.username===n&&u.active));
      recipientsHint.textContent=`将推送给：${list.join('、')}${bad.length?`（注意：${bad.join('、')} 不存在或已停用）`:''}`;
      recipientsHint.classList.toggle('field-error',bad.length>0);
    }else{
      recipientsHint.classList.toggle('field-error',activeUsers.length===0);
      recipientsHint.textContent=activeUsers.length?`留空将推送给全部启用账号：${activeUsers.join('、')}`:'当前没有启用的账号，且未填写接收人；请先启用账号或填写接收账号';
    }
  };
  const updateTokenWarning=()=>{
    const id=Number(form.elements.token_id.value||0);
    const t=tokens.find(t=>Number(t.id)===id);
    let msg='';
    if(id&&!t)msg='所选推送令牌不存在，将回退到账号绑定或默认令牌';
    else if(t&&!t.enabled)msg='所选推送令牌已停用，将回退到账号绑定或默认令牌';
    else if(t&&t.expires_at&&String(t.expires_at).slice(0,10)<new Date().toISOString().slice(0,10))msg=`所选推送令牌已于 ${String(t.expires_at).slice(0,10)} 过期，请到系统设置更新令牌或改选其他渠道`;
    tokenWarning.textContent=msg;tokenWarning.hidden=!msg;
  };

  // Preview devices covered: real data first, sample fallback when there
  // is no device record to render.
  const currentMode=()=>form.elements.trigger_mode.value;
  const parseOffsets=()=>String(form.elements.offsets_text.value||'').split(',').map(s=>Number(s.trim())).filter(Number.isFinite);
  const payloadForPreview=()=>{
    const t=templates.find(t=>Number(t.id)===Number(form.elements.template_id.value||0));
    const mode=currentMode();
    const effectiveType=mode==='cycle'?'cycle':(t?.kind||type);
    const offsets=parseOffsets();
    return {
      t,effectiveType,
      body:{
        kind:effectiveType,title:t?t.title_template:'',content:t?t.body_template:'',item:t?t.item_template:'',format:t?t.format:'markdown',
        offsets,
        window_days:offsets.length?Math.max(...offsets):90,
        horizon_days:Number(form.elements.horizon_days.value||90)||90,
      },
    };
  };
  const renderPreviewResult=(d,real,err)=>{
    previewData=d;
    box.classList.remove('plain');
    let html='';
    if(d.title)html+=`<div class="preview-title">${esc(d.title)}</div>`;
    const content=d.html||esc(d.content||'').replace(/\n/g,'<br>');
    html+=`<div class="preview-content preview-html">${content}</div>`;
    if(d.item)html+=`<div class="preview-label">明细行示例</div><pre class="preview-content">${esc(d.item)}</pre>`;
    box.innerHTML=html;
    box.classList.toggle('plain',d.format==='html');
    box.classList.remove('expanded');
    previewToggle.hidden=true;previewToggle.setAttribute('aria-expanded','false');previewToggle.textContent='展开全部';
    let meta='';
    if(real){
      const n=Number(d.window_count||0);
      meta=`覆盖 ${n} 台设备`;
      if(n===0)meta='窗口内暂无设备（以下使用最近设备作为示例布局）';
    }else{
      meta='示例数据预览'+(err?`（真实数据不可用：${err}）`:'');
    }
    previewMeta.textContent=meta;
    setTimeout(()=>{
      if(box.scrollHeight>box.clientHeight+4){previewToggle.hidden=false}
    },20);
  };
  const refreshPreview=async(immediate=false)=>{
    clearTimeout(previewTimer);
    const run=async()=>{
      const seq=++previewSeq;
      const {t,effectiveType,body}=payloadForPreview();
      if(!t){box.innerHTML='<span class="muted">暂无模板，请先在“推送模板”里新增一份</span>';previewMeta.textContent='暂无模板';previewData=null;return}
      previewMeta.textContent='正在生成预览…';
      const payload={...body,kind:effectiveType,mode:'real'};
      try{
        const r=await api('/preview/strategy',{method:'POST',body:JSON.stringify(payload)});
        if(seq!==previewSeq||!wrap.isConnected)return;
        renderPreviewResult(r.data,true);
      }catch(e){
        if(seq!==previewSeq||!wrap.isConnected)return;
        try{
          const r=await api('/preview/strategy',{method:'POST',body:JSON.stringify({...payload,mode:'sample'})});
          if(seq!==previewSeq||!wrap.isConnected)return;
          renderPreviewResult(r.data,false,e.message);
        }catch(e2){
          if(seq!==previewSeq||!wrap.isConnected)return;
          box.innerHTML='<span class="muted">预览生成失败：'+esc(e2.message)+'</span>';
          previewMeta.textContent='预览失败';previewData=null;
        }
      }
    };
    if(immediate)await run();else previewTimer=setTimeout(run,350);
  };
  previewToggle.onclick=()=>{
    const open=!box.classList.contains('expanded');
    box.classList.toggle('expanded',open);
    previewToggle.textContent=open?'收起':'展开全部';
    previewToggle.setAttribute('aria-expanded',String(open));
  };
  form.elements.horizon_days.addEventListener('input',()=>refreshPreview());

  // Schedule validation and next fires.
  const setCronError=msg=>{
    cronError.textContent=msg||'';cronError.hidden=!msg;
    cronInput.setAttribute('aria-invalid',msg?'true':'false');
    if(msg)cronInput.classList.add('invalid');else cronInput.classList.remove('invalid');
  };
  const validateCronNow=async()=>{
    const expr=String(cronInput.value||'').trim();
    cronChecking=true;cronValid=false;
    if(!expr){setCronError('请输入 Cron 表达式（分 时 日 月 周）');cronChecking=false;return false}
    try{
      await api('/cron-describe',{method:'POST',body:JSON.stringify({expr})});
      cronValid=true;setCronError('');cronChecking=false;return true;
    }catch(e){
      setCronError('计划无效：'+e.message);cronValid=false;cronChecking=false;return false;
    }
  };
  const refreshTrigger=async()=>{
    const mode=currentMode();
    wrap.querySelectorAll('.tf').forEach(el=>{el.hidden=!el.classList.contains('tf-'+mode)});
    wrap.querySelector('#monthlyDayHint').hidden=mode!=='monthly';
    const seq=++triggerSeq;
    if(mode==='cycle'){
      clearTimeout(cronCheckTimer);setCronError('');cronValid=false;
      triggerHint.textContent=`到期前 ${form.elements.cycle_threshold.value} 天内，每 ${form.elements.cycle_interval.value} 天提醒一次。`;
      nextFiresEl.hidden=true;nextFiresEl.innerHTML='';
      triggerHint.classList.remove('field-error');
      refreshPreview();
      return;
    }
    const expr=mode==='custom'?String(cronInput.value||'').trim():uiToCron(mode,form.elements);
    if(!expr){
      triggerHint.textContent='请选择具体时间';
      nextFiresEl.hidden=true;nextFiresEl.innerHTML='';
      if(mode==='custom')setCronError('请输入 Cron 表达式（分 时 日 月 周）');
      refreshPreview();
      return;
    }
    triggerHint.classList.remove('field-error');
    triggerHint.textContent=`推送时间：${mode==='custom'?expr:humanSchedule(mode,form.elements)}；正在确认下次推送时间…`;
    try{
      const r=await api('/cron-describe',{method:'POST',body:JSON.stringify({expr})});
      if(seq!==triggerSeq||!wrap.isConnected)return;
      setCronError('');
      cronValid=true;
      if(r.data.timezone)timezoneLine.textContent=`当前时区：${r.data.timezone}（UTC${r.data.timezone_offset||''}）`;
      triggerHint.textContent=`推送时间：${r.data.describe}，下次 ${r.data.next}`;
      triggerHint.classList.remove('field-error');
      const fires=r.data.next_fires||[];
      nextFiresEl.innerHTML=fires.length?fires.map((f,i)=>`<li><span>第 ${i+1} 次</span><b>${esc(f)}</b></li>`).join(''):'<li class="muted">未来暂无触发时间</li>';
      nextFiresEl.hidden=false;
      refreshPreview();
    }catch(e){
      if(seq!==triggerSeq||!wrap.isConnected)return;
      cronValid=false;
      triggerHint.textContent=mode==='custom'?'Cron 表达式无效，请修正后再保存。':'推送时间无效，请检查时间字段。';
      triggerHint.classList.add('field-error');
      nextFiresEl.hidden=true;nextFiresEl.innerHTML='';
      if(mode==='custom')setCronError('计划无效：'+e.message);
      refreshPreview();
    }
  };
  form.elements.trigger_mode.onchange=()=>{setCronError('');refreshTrigger()};
  ['daily_hour','daily_min','weekly_day','weekly_hour','weekly_min','monthly_day2','monthly_hour','monthly_min','cycle_threshold','cycle_interval'].forEach(n=>{form.elements[n].addEventListener('change',()=>{if(n==='monthly_day2')validateMonthlyDayInline();refreshTrigger()})});
  cronInput.addEventListener('input',()=>{
    clearTimeout(cronCheckTimer);
    cronValid=false;
    const expr=cronInput.value.trim();
    if(!expr){setCronError('请输入 Cron 表达式（分 时 日 月 周）');triggerHint.textContent='请选择具体时间';nextFiresEl.hidden=true;return}
    cronCheckTimer=setTimeout(async()=>{
      const ok=await validateCronNow();
      if(ok)refreshTrigger();else{triggerHint.textContent='Cron 表达式无效，请修正后再保存。';triggerHint.classList.add('field-error');nextFiresEl.hidden=true;nextFiresEl.innerHTML=''}
    },300);
  });
  wrap.querySelectorAll('.cron-example').forEach(b=>b.onclick=()=>{cronInput.value=b.dataset.expr;setCronError('');refreshTrigger()});
  // Fetch the timezone even when the strategy is cycle and no cron fires.
  api('/cron-describe',{method:'POST',body:JSON.stringify({expr:'0 9 * * *'})}).then(r=>{
    if(wrap.isConnected&&r.data.timezone&&timezoneLine.textContent.includes('正在读取'))timezoneLine.textContent=`当前时区：${r.data.timezone}（UTC${r.data.timezone_offset||''}）`;
  }).catch(()=>{timezoneLine.textContent='当前时区：读取失败，请检查系统设置';});

  const validateMonthlyDayInline=()=>{
    const mode=currentMode();
    if(mode!=='monthly'){monthlyDayError.hidden=true;monthlyDayInput.setAttribute('aria-invalid','false');return true}
    const raw=String(monthlyDayInput.value||'').trim();
    const n=Number(raw);
    if(!raw||!Number.isInteger(n)||n<1||n>28){
      monthlyDayError.textContent='每月日期仅支持 1–28 日的整数，请修改后再保存';
      monthlyDayError.hidden=false;
      monthlyDayInput.setAttribute('aria-invalid','true');monthlyDayInput.classList.add('invalid');
      return false;
    }
    monthlyDayError.hidden=true;monthlyDayInput.setAttribute('aria-invalid','false');monthlyDayInput.classList.remove('invalid');
    return true;
  };

  // Template switching: warn before the layout/type changes, and offer
  // editing the selected template in place.
  const templateSelect=form.elements.template_id;
  const refreshTemplateOptions=sel=>{
    const groups=['milestone','monthly','cycle'].map(k=>({label:kindLabel(k),items:templates.filter(t=>t.kind===k)})).filter(g=>g.items.length);
    const html=groups.map(g=>`<optgroup label="${esc(g.label)}">${g.items.map(t=>`<option value="${t.id}" ${Number(sel)===Number(t.id)?'selected':''}>${esc(t.name)}（${kindLabel(t.kind)} · ${formatLabelSafe(t.format)}）</option>`).join('')}</optgroup>`).join('');
    templateSelect.innerHTML=html||'<option value="0">暂无模板</option>';
    if(templates.some(t=>Number(t.id)===Number(sel)))templateSelect.value=String(sel);
    selectedTemplateId=Number(templateSelect.value||0);currentTemplateId=selectedTemplateId;
  };
  templateSelect.onchange=async()=>{
    const nextId=Number(templateSelect.value||0);
    const prev=templates.find(t=>Number(t.id)===Number(currentTemplateId));
    const next=templates.find(t=>Number(t.id)===nextId);
    if(prev&&next&&nextId!==Number(currentTemplateId)){
      const changed=(prev.kind!==next.kind||prev.format!==next.format);
      const ok=await confirmDialog({
        title:'切换推送模板',
        message:`切换模板会改变消息的布局/类型：${prev.name}（${kindLabel(prev.kind)} · ${formatLabelSafe(prev.format)}） → ${next.name}（${kindLabel(next.kind)} · ${formatLabelSafe(next.format)}）。策略类型与消息布局会按新模板调整，是否继续？`,
        confirmText:'切换模板',
      });
      if(!ok){templateSelect.value=String(currentTemplateId);return}
      templateNotice.hidden=false;
      templateNotice.textContent=changed?`已切换模板：消息布局/类型由“${kindLabel(prev.kind)} · ${formatLabelSafe(prev.format)}”变为“${kindLabel(next.kind)} · ${formatLabelSafe(next.format)}”，策略保存后将按新模板类型发送。`:`已切换模板为“${next.name}”（${kindLabel(next.kind)} · ${formatLabelSafe(next.format)}）。`;
    }else{
      templateNotice.hidden=true;templateNotice.textContent='';
    }
    currentTemplateId=nextId;selectedTemplateId=nextId;
    refreshPreview(true);
  };
  wrap.querySelector('#editSelectedTemplate').onclick=()=>{
    const t=templates.find(t=>Number(t.id)===Number(templateSelect.value||0));
    if(!t){toast('请先选择一份模板','warning');return}
    templateModal(t,{onSaved:saved=>{
      if(saved){
        const idx=templates.findIndex(x=>Number(x.id)===Number(saved.id));
        if(idx>=0)templates[idx]=saved;else templates.push(saved);
      }
      refreshTemplateOptions(Number(saved?.id||templateSelect.value||0));
      templateNotice.hidden=false;
      templateNotice.textContent='模板已更新，预览与策略引用的内容会使用最新模板内容。';
      refreshPreview(true);
    }});
  };

  form.elements.recipients_text.addEventListener('input',updateRecipientsHint);
  form.elements.token_id.addEventListener('change',updateTokenWarning);
  updateRecipientsHint();updateTokenWarning();

  // Inline validation for name and monthly day.
  nameInput.addEventListener('blur',()=>{
    if(!String(nameInput.value||'').trim()){nameError.textContent='策略名称必填';nameError.hidden=false;nameInput.setAttribute('aria-invalid','true');nameInput.classList.add('invalid')}
    else{nameError.hidden=true;nameInput.setAttribute('aria-invalid','false');nameInput.classList.remove('invalid')}
  });
  nameInput.addEventListener('input',()=>{if(nameError.textContent){nameError.hidden=true;nameInput.setAttribute('aria-invalid','false');nameInput.classList.remove('invalid')}});

  // Initial schedule and preview.
  refreshTrigger();

  // Draft test push sends the currently rendered preview without closing
  // the dialog; the actual receiver and outcome show in the footer.
  const testResultEl=wrap.querySelector('#draftTestResult');
  const draftTestBtn=wrap.querySelector('#draftTestBtn');
  const renderDraftTestResult=(ok,msg,data)=>{
    testResultEl.innerHTML=`<div class="test-result ${ok?'ok':'fail'}">${esc(msg)}${data&&data.receiver?` · 实际接收：<b>${esc(data.receiver)}</b>（${esc(data.channel||'默认渠道')}）`:''}${data&&data.recipients_text?` · 策略接收账号：${esc(data.recipients_text)}`:''}${data&&data.msg_id?` · 流水号 ${esc(data.msg_id)}`:''}${data&&data.recorded?` · 已写入该策略推送记录`:''}</div>`;
  };
  draftTestBtn.onclick=async()=>{
    draftTestBtn.disabled=true;const label=draftTestBtn.textContent;draftTestBtn.textContent='发送中…';
    try{
      if(!previewData)await refreshPreview(true);
      if(!previewData){throw Error('请先生成有效预览后再测试')}
      const t=templates.find(t=>Number(t.id)===Number(templateSelect.value||0));
      const targets=String(form.elements.recipients_text.value||'').split(',').map(s=>s.trim()).filter(Boolean);
      const r=await action('/strategies/test','POST',{
        title:previewData.title||('策略测试：'+(form.elements.name.value||'未命名策略')),
        content:previewData.content||'',name:form.elements.name.value||'未命名策略',
        token_id:Number(form.elements.token_id.value||0),recipients:JSON.stringify(targets),
        format:t?t.format:(previewData.format||'markdown'),
        strategy_id:Number(x.id||0),
      });
      renderDraftTestResult(true,'测试推送已发送',r.data);
      toast('测试推送已发送'+((r.data&&r.data.receiver)?`，实际接收：${r.data.receiver}`:'')+((r.data&&r.data.recorded)?'，已写入推送记录':''),'success');
    }catch(e){
      renderDraftTestResult(false,'测试推送失败：'+e.message,null);
      toast('测试推送失败：'+e.message,'error');
    }finally{draftTestBtn.disabled=false;draftTestBtn.textContent='测试当前内容'}
  };

  form.onsubmit=async e=>{
    e.preventDefault();
    if(saving)return;
    saveError.hidden=true;saveError.textContent='';
    // Field validation first; inline errors stay next to the field.
    const name=String(form.elements.name.value||'').trim();
    if(!name){nameError.textContent='策略名称必填';nameError.hidden=false;nameInput.setAttribute('aria-invalid','true');nameInput.classList.add('invalid');nameInput.focus();toast('请填写策略名称','warning');return}
    if(name.length>100){nameError.textContent='策略名称不能超过 100 个字符';nameError.hidden=false;nameInput.setAttribute('aria-invalid','true');nameInput.classList.add('invalid');nameInput.focus();return}
    nameError.hidden=true;nameInput.setAttribute('aria-invalid','false');nameInput.classList.remove('invalid');
    let monthlyDay=Number(x.monthly_day||1);
    const mode=currentMode();
    if(mode==='monthly'){
      if(!validateMonthlyDayInline()){monthlyDayInput.focus();toast('请修正每月日期','warning');return}
      monthlyDay=Number(monthlyDayInput.value);
    }
    let cronExpr='';
    let cycleThreshold=0,cycleInterval=0;
    if(mode==='daily'||mode==='weekly'||mode==='monthly'){
      cronExpr=uiToCron(mode,form.elements);
    }else if(mode==='custom'){
      cronExpr=String(cronInput.value||'').trim();
      if(!cronExpr){setCronError('请输入 Cron 表达式（分 时 日 月 周）');cronInput.focus();toast('请填写 Cron 表达式','warning');return}
      const ok=await validateCronNow();
      if(!ok){cronInput.focus();toast('Cron 表达式无效，请修正后再保存','warning');return}
    }else if(mode==='cycle'){
      cycleThreshold=Number(form.elements.cycle_threshold.value||30);
      cycleInterval=Number(form.elements.cycle_interval.value||7);
      if(!Number.isFinite(cycleThreshold)||cycleThreshold<1){form.elements.cycle_threshold.focus();toast('到期前提醒天数应为大于 0 的整数','warning');return}
      if(!Number.isFinite(cycleInterval)||cycleInterval<1){form.elements.cycle_interval.focus();toast('提醒间隔天数应为大于 0 的整数','warning');return}
    }
    const rawOffsets=String(form.elements.offsets_text.value||'').split(',').map(s=>s.trim()).filter(Boolean);
    const offsets=rawOffsets.map(Number);
    if(offsets.some(n=>!Number.isFinite(n)||n<0||!Number.isInteger(n))){
      saveError.textContent='提醒档位请填写以逗号分隔的非负整数，例如：90,60,30,7,0';saveError.hidden=false;form.elements.offsets_text.focus();return;
    }
    const t=templates.find(t=>Number(t.id)===Number(templateSelect.value||0));
    if(!t){saveError.textContent='请选择推送模板；如果还没有模板，请先到“推送模板”页新增一份';saveError.hidden=false;return}
    const effectiveType=mode==='cycle'?'cycle':(t.kind||type);
    const horizonDays=Number(form.elements.horizon_days.value||90);
    if(!Number.isFinite(horizonDays)||horizonDays<1){form.elements.horizon_days.focus();toast('汇总范围应为大于 0 的整数','warning');return}
    const v={
      name,
      type:effectiveType,
      enabled:form.elements.enabled.checked,
      template_id:t.id,
      cron_expr:cronExpr,
      offsets:offsets.length?offsets:[90,60,30,7,0],
      monthly_day:monthlyDay,
      horizon_days:horizonDays,
      cycle_threshold:cycleThreshold||x.cycle_threshold||30,
      cycle_interval:cycleInterval||x.cycle_interval||7,
      recipients:String(form.elements.recipients_text.value||'').split(',').map(s=>s.trim()).filter(Boolean),
      token_id:Number(form.elements.token_id.value||0),
      template:'',title_template:'',item_template:'',
      format:t.format||'markdown',
      sort_order:x.sort_order??0,
    };
    saving=true;wrap._locked=true;
    saveBtn.disabled=true;saveBtn.textContent='保存中…';saveBtn.setAttribute('aria-busy','true');
    draftTestBtn.disabled=true;
    try{
      const r=await action('/strategies'+(x.id?'/'+x.id:''),x.id?'PUT':'POST',v);
      const saved=r.data||v;
      saving=false;dirty=false;closed=true;wrap.remove();
      let msg='策略已保存';
      if(v.cron_expr){
        try{const d=await api('/cron-describe',{method:'POST',body:JSON.stringify({expr:v.cron_expr})});msg+='，推送时间：'+d.data.describe+'，下次 '+d.data.next}catch(_){}
      }
      toast(msg,'success',{duration:5000});
      if(opts.onSaved)opts.onSaved(saved);else strategies();
    }catch(err){
      saving=false;wrap._locked=false;
      saveBtn.disabled=false;saveBtn.textContent='保存策略';saveBtn.removeAttribute('aria-busy');
      draftTestBtn.disabled=false;
      saveError.textContent='保存失败：'+err.message;saveError.hidden=false;
      saveError.scrollIntoView({block:'nearest'});
      toast('保存失败：'+err.message,'error');
    }
  };
}

// templateResetModal previews the line diff between the current words of a
// built-in template and the words a reset restores, then resets on confirm.
async function templateResetModal(t){
  if(!t)return;
  let d;
  try{d=(await api('/push-templates/'+t.id+'/reset-preview')).data}catch(e){toast('读取重置差异失败：'+e.message,'error');return}
  const escapeHtml=s=>esc(s);
  const diffLines=(cur,def)=>{
    const a=String(cur||'').split('\n'),b=String(def||'').split('\n');
    const dp=Array.from({length:a.length+1},()=>Array(b.length+1).fill(0));
    for(let i=a.length-1;i>=0;i--)for(let j=b.length-1;j>=0;j--)dp[i][j]=a[i]===b[j]?dp[i+1][j+1]+1:Math.max(dp[i+1][j],dp[i][j+1]);
    const out=[];let i=0,j=0;
    while(i<a.length&&j<b.length){
      if(a[i]===b[j]){out.push({type:'same',text:a[i]});i++;j++}
      else if(dp[i+1][j]>=dp[i][j+1]){out.push({type:'del',text:a[i]});i++}
      else{out.push({type:'add',text:b[j]});j++}
    }
    while(i<a.length){out.push({type:'del',text:a[i++]})}
    while(j<b.length){out.push({type:'add',text:b[j++]})}
    return out;
  };
  const section=(label,cur,def)=>{
    if((cur||'')===(def||''))return `<div class="diff-section"><h4>${label}</h4><p class="muted">与内置默认一致，无需修改。</p></div>`;
    const lines=diffLines(cur,def);
    return `<div class="diff-section"><h4>${label}</h4><div class="diff-lines" role="group" aria-label="${label}差异">${lines.map(l=>`<div class="diff-line diff-${l.type}"><span class="diff-sign" aria-hidden="true">${l.type==='add'?'+':l.type==='del'?'-':' '}</span><span>${escapeHtml(l.text)||'&nbsp;'}</span></div>`).join('')}</div></div>`;
  };
  const cur=d.current||{},def=d.default||{};
  const html=`<p>把内置模板“${esc(d.name)}”重置为默认内容？下方 <span class="diff-del">红色删除线</span> 为将被移除的内容，<span class="diff-add">绿色</span> 为将恢复的内容。</p>
    ${section('消息标题',cur.title_template,def.title_template)}
    ${section('消息正文',cur.body_template,def.body_template)}
    ${(cur.item_template||def.item_template)?section('汇总明细行',cur.item_template,def.item_template):''}`;
  const ok=await confirmDialog({title:'重置内置模板',html,confirmText:'确认重置',danger:true});
  if(!ok)return;
  try{await action('/push-templates/'+t.id+'/reset','POST',{});toast(`模板“${t.name}”已重置为默认内容`,'success');strategies()}catch(e){toast('重置失败：'+e.message,'error')}
}

// templateModal opens the editor of a message template. The name is
// validated against the other templates as it is typed, and the sample
// preview follows the words with a short debounce.
async function templateModal(t={},opts={}){
  let formats=[],allTemplates=[];
  try{
    const [fRes,tRes]=await Promise.all([api('/message-formats'),api('/push-templates').catch(()=>({data:[]}))]);
    formats=fRes.data||[];allTemplates=tRes.data||[];
  }catch(e){toast('读取模板格式失败：'+e.message,'error');return}
  let kind=t.kind||'milestone';
  const format=t.format||'markdown';
  const isEdit=!!t.id;
  const wrap=document.createElement('div');
  wrap.className='modal-backdrop';
  wrap.innerHTML=`<section class="modal modal-wide modal-sticky template-modal" aria-labelledby="templateModalTitle">
    <div class="modal-head">
      <div><h2 id="templateModalTitle">${isEdit?'编辑模板':'新增模板'}${t.name?` — ${esc(t.name)}`:''}</h2>${isEdit?`<span class="badge ${t.builtin?'plain-badge':'custom-badge'}">${t.builtin?'内置模板':'自定义模板'}</span>`:''}</div>
      <button type="button" class="icon-btn modal-x" aria-label="关闭模板编辑弹窗">×</button>
    </div>
    <form class="template-form" id="templateForm" novalidate>
      <div class="modal-body" id="templateModalBody">
        <div class="form-grid">
          <label class="span-2">模板名称<span class="req" aria-hidden="true">*</span><input name="name" required maxlength="100" value="${esc(t.name||'我的模板')}" autocomplete="off" aria-describedby="tplNameError"><span class="field-error" id="tplNameError" role="alert" hidden></span></label>
          <label>适用类型<select name="kind" ${isEdit?'disabled':''}>${Object.entries(KIND_LABELS).map(([k,l])=>`<option value="${k}" ${kind===k?'selected':''}>${l}</option>`).join('')}</select><span class="muted small" id="kindHint">${esc(KIND_DESC[kind]||'')}</span></label>
          ${isEdit?'<div class="muted small field-note">编辑时不可更改适用类型；如需其他类型的布局，可复制模板后修改正文占位符。</div>':''}
          <div class="span-2">${templateEditor({kind,title:t.title_template||'',content:t.body_template||'',item:t.item_template||'',format,formats})}</div>
        </div>
      </div>
      <div class="modal-footer">
        <div class="footer-left">
          <span class="dirty-hint muted small" id="tplDirtyHint" hidden>有未保存的修改</span>
          <div class="error footer-error" id="tplSaveError" role="alert" hidden></div>
        </div>
        <div class="footer-actions">
          <button type="button" class="secondary cancel">取消</button>
          <button type="submit" class="save-btn" id="saveTemplateBtn">保存模板</button>
        </div>
      </div>
    </form>
  </section>`;
  document.body.append(wrap);
  wrap._formats=formats;wrap._format=format;wrap._kind=kind;
  const form=wrap.querySelector('form');
  const areas={template:form.elements.template,title_template:form.elements.title_template};
  const itemArea=form.elements.item_template;
  const box=wrap.querySelector('#previewBox');
  const nameInput=form.elements.name;
  const nameError=wrap.querySelector('#tplNameError');
  const saveError=wrap.querySelector('#tplSaveError');
  const saveBtn=wrap.querySelector('#saveTemplateBtn');
  const kindSelect=form.elements.kind;
  let dirty=false,userEdited=false,saving=false,closed=false;
  let sampleTimer=null,sampleSeq=0;

  const snapshot=()=>JSON.stringify({
    name:nameInput.value,kind,format:form.elements.format.value,
    title:areas.title_template.value,body:areas.template.value,item:itemArea?itemArea.value:'',
  });
  const initial=snapshot();
  const updateDirty=()=>{dirty=snapshot()!==initial;wrap.querySelector('#tplDirtyHint').hidden=!dirty};
  form.addEventListener('input',()=>{userEdited=true;updateDirty()});
  form.addEventListener('change',()=>{userEdited=true;updateDirty()});

  const attemptClose=async()=>{
    if(saving)return;
    if(!dirty){closed=true;wrap.remove();return}
    const ok=await confirmDialog({title:'放弃未保存的修改？',message:'模板还有未保存的修改，关闭后将丢失。',confirmText:'放弃修改',danger:true});
    if(ok){closed=true;wrap.remove()}
  };
  wrap._onClose=attemptClose;
  wrap.querySelector('.modal-x').onclick=attemptClose;
  wrap.querySelector('.cancel').onclick=attemptClose;

  const validateName=()=>{
    const name=String(nameInput.value||'').trim();
    let msg='';
    if(!name)msg='模板名称必填';
    else if([...name].length>100)msg='模板名称不能超过 100 个字符';
    else if((allTemplates||[]).some(x=>Number(x.id)!==Number(t.id||0)&&String(x.name||'').trim().toLowerCase()===name.toLowerCase()))msg='模板名称已存在，请换一个名称';
    nameError.textContent=msg;nameError.hidden=!msg;
    nameInput.setAttribute('aria-invalid',msg?'true':'false');
    nameInput.classList.toggle('invalid',!!msg);
    return !msg;
  };
  nameInput.addEventListener('input',validateName);

  const refreshMarkers=()=>{
    const lists=wrap.querySelectorAll('.marker-list');
    if(lists[0])lists[0].innerHTML=markerList(kind,false).map(m=>`<button type="button" class="marker" data-key="${m.key}" title="${esc(m.label)}">${esc(m.label)}<code>{{${m.key}}}</code></button>`).join('');
    if(lists[1])lists[1].innerHTML=markerList(kind,true).map(m=>`<button type="button" class="marker" data-key="${m.key}" title="${esc(m.label)}">${esc(m.label)}<code>{{${m.key}}}</code></button>`).join('');
    bindMarkers(wrap,areas);
  };
  const refreshPresetOptions=()=>{
    const f=formats.find(x=>x.value===form.elements.format.value);
    if(form.elements.preset)form.elements.preset.innerHTML=`<option value="">选择后填入…</option>${presetOptions(kind,f?.labels)}`;
  };
  const refreshItemVisibility=()=>{
    if(itemArea){const row=itemArea.closest('label');if(row)row.hidden=kind!=='monthly'}
  };
  refreshMarkers();refreshPresetOptions();refreshItemVisibility();

  const refreshFormat=()=>{
    const f=formats.find(x=>x.value===form.elements.format.value);
    const hint=wrap.querySelector('.format-hint');
    if(hint)hint.textContent=f?f.hint:'';
  };
  refreshFormat();
  form.elements.format.onchange=async()=>{
    refreshFormat();
    await chooseFormat(wrap,form.elements.format,box);
    refreshFormat();updateDirty();
    renderSample('sample');
  };
  kindSelect.onchange=()=>{
    kind=kindSelect.value;wrap._kind=kind;
    wrap.querySelector('#kindHint').textContent=KIND_DESC[kind]||'';
    refreshMarkers();refreshPresetOptions();refreshItemVisibility();updateDirty();renderSample('sample');
  };
  const presetSelect=form.elements.preset;
  if(presetSelect)presetSelect.onchange=async()=>{
    const name=presetSelect.value;presetSelect.value='';
    if(!name)return;
    const ok=await applyPreset(wrap,form.elements.format.value,name);
    if(!ok)toast('该格式没有这个预设模板','warning');
    updateDirty();renderSample('sample');
  };

  const renderSample=(mode='sample')=>{
    clearTimeout(sampleTimer);
    const run=async()=>{
      const seq=++sampleSeq;
      box.innerHTML='<span class="muted">正在生成预览…</span>';
      try{
        const r=await api('/preview/strategy',{method:'POST',body:JSON.stringify({kind,mode,title:areas.title_template.value,content:areas.template.value,item:itemArea?.value||'',format:form.elements.format.value})});
        if(seq!==sampleSeq||!wrap.isConnected)return;
        const d=r.data;
        box.innerHTML=(d.title?`<div class="preview-title">${esc(d.title)}</div>`:'')+`<div class="preview-content preview-html">${d.html||esc(d.content||'')}</div>`+((d.item&&kind==='monthly')?`<div class="preview-label">明细行示例</div><pre class="preview-content">${esc(d.item)}</pre>`:'');
        box.classList.toggle('plain',d.format==='html');
        const meta=wrap.querySelector('#templatePreviewMeta');
        if(meta)meta.textContent=mode==='real'?`真实数据预览 · 覆盖 ${Number(d.window_count||0)} 台设备`:'示例数据预览';
        const expandBtn=wrap.querySelector('#templatePreviewExpand');
        const long=box.scrollHeight>box.clientHeight+4;
        if(expandBtn)expandBtn.hidden=!long&&!box.classList.contains('expanded');
      }catch(e){
        if(seq!==sampleSeq||!wrap.isConnected)return;
        box.innerHTML='<span class="muted">示例生成失败：'+esc(e.message)+'</span>';
      }
    };
    if(mode==='sample')sampleTimer=setTimeout(run,350);else run();
  };
  [areas.template,areas.title_template,itemArea].forEach(a=>{if(a)a.addEventListener('input',()=>{updateDirty();renderSample('sample')})});
  // The templateEditor preview buttons: real data or sample.
  const wirePreviewButtons=()=>{
    const side=wrap.querySelector('.editor-preview');
    if(!side)return;
    const h4=side.querySelector('h4');
    if(h4){
      const meta=document.createElement('p');meta.id='templatePreviewMeta';meta.className='muted small';meta.textContent='示例数据预览';h4.append(' ',meta);
    }
    const toolbar=side.querySelector('.preview-toolbar');
    if(toolbar){
      const expand=document.createElement('button');expand.type='button';expand.id='templatePreviewExpand';expand.className='secondary link-btn';expand.textContent='展开全部';expand.hidden=true;expand.setAttribute('aria-expanded','false');
      expand.onclick=()=>{
        const open=!box.classList.contains('expanded');box.classList.toggle('expanded',open);
        expand.textContent=open?'收起':'展开全部';expand.setAttribute('aria-expanded',String(open));
      };
      toolbar.append(expand);
      toolbar.querySelector('#previewReal')?.addEventListener('click',()=>renderSample('real'));
      toolbar.querySelector('#previewSample')?.addEventListener('click',()=>renderSample('sample'));
    }
    box.classList.remove('muted');
  };
  wirePreviewButtons();
  renderSample('sample');

  form.onsubmit=async e=>{
    e.preventDefault();
    if(saving)return;
    saveError.hidden=true;saveError.textContent='';
    if(!validateName()){nameInput.focus();toast('请修正模板名称','warning');return}
    if(!areas.template.value.trim()){saveError.textContent='消息内容不能为空';saveError.hidden=false;areas.template.focus();return}
    const v={
      name:String(nameInput.value||'').trim(),
      kind,format:form.elements.format.value,
      title_template:areas.title_template.value,
      body_template:areas.template.value,
      item_template:itemArea?.value||'',
    };
    saving=true;wrap._locked=true;
    saveBtn.disabled=true;saveBtn.textContent='保存中…';saveBtn.setAttribute('aria-busy','true');
    try{
      const r=await action('/push-templates'+(t.id?'/'+t.id:''),t.id?'PUT':'POST',v);
      const saved=r.data||{...t,...v};
      saving=false;dirty=false;closed=true;wrap.remove();
      toast(t.id?'模板已保存':'模板已创建','success');
      if(opts.onSaved)opts.onSaved(saved);else strategies();
    }catch(err){
      saving=false;wrap._locked=false;
      saveBtn.disabled=false;saveBtn.textContent='保存模板';saveBtn.removeAttribute('aria-busy');
      if(/名称/.test(err.message||'')){
        nameError.textContent=err.message;nameError.hidden=false;nameInput.setAttribute('aria-invalid','true');nameInput.classList.add('invalid');nameInput.focus();
      }else{
        saveError.textContent='保存失败：'+err.message;saveError.hidden=false;saveError.scrollIntoView({block:'nearest'});
      }
      toast('保存失败：'+err.message,'error');
    }
  };
}

// strategyRecordsModal shows the push records of one strategy straight from
// the card, without leaving the notification page.
async function strategyRecordsModal(x){
  if(!x)return;
  const admin=state.user&&state.user.role==='admin';
  const wrap=document.createElement('div');
  wrap.className='modal-backdrop';
  wrap.innerHTML=`<section class="modal modal-wide modal-sticky records-modal" aria-labelledby="recordsTitle">
    <div class="modal-head"><div><h2 id="recordsTitle">推送记录 — ${esc(x.name)}</h2><p class="muted small">该策略最近 200 条推送记录</p></div><button type="button" class="icon-btn modal-x" aria-label="关闭推送记录">×</button></div>
    <div class="records-body" id="recordsBody"><div class="loading" role="status">正在加载推送记录…</div></div>
    <div class="modal-footer"><div class="footer-left"><span class="muted small">可在系统日志/通知记录中查看全部记录。</span></div><div class="footer-actions"><button type="button" class="secondary cancel">关闭</button></div></div>
  </section>`;
  document.body.append(wrap);
  const bodyEl=wrap.querySelector('#recordsBody');
  const close=()=>wrap.remove();
  wrap._onClose=close;
  wrap.querySelector('.modal-x').onclick=close;
  wrap.querySelector('.cancel').onclick=close;
  const load=async()=>{
    bodyEl.innerHTML='<div class="loading" role="status">正在加载推送记录…</div>';
    try{
      const rows=(await api('/strategies/'+x.id+'/notifications')).data||[];
      if(!rows.length){bodyEl.innerHTML=`<div class="empty state-box"><p>该策略还没有推送记录。</p><p class="muted small">策略定时触发、主界面“测试推送”或编辑界面“测试当前内容”后，记录会显示在这里。</p></div>`;return}
      const statusBadgeClass=s=>s==='sent'?'ok':s==='failed'?'bad':s==='pending'?'warn':'';
      bodyEl.innerHTML=`<div class="table-wrap"><table class="records-table"><thead><tr><th>时间</th><th>状态</th><th>触发</th><th>接收人/渠道</th><th>标题</th><th>失败原因</th><th>操作</th></tr></thead><tbody>${rows.map(r=>`<tr>
        <td>${esc(notificationFormatTime(r.sent_at||r.created_at))}</td>
        <td><span class="badge ${statusBadgeClass(r.status)}">${esc(pushStatusLabel(r.status))}</span></td>
        <td>${esc(r.trigger||'')}</td>
        <td>${esc(r.recipient||'')}${r.token_name?` · ${esc(r.token_name)}`:''}${r.channel?' · '+esc(r.channel):''}</td>
        <td class="wrap-cell">${esc(r.title||'')}${r.attempts?`<span class="muted small">（尝试 ${r.attempts} 次）</span>`:''}</td>
        <td class="wrap-cell error-cell">${esc(r.error||'')}</td>
        <td>${admin&&r.status!=='sent'?`<button type="button" class="secondary retry-record" data-id="${r.id}">重试</button>`:'—'}</td>
      </tr>`).join('')}</tbody></table></div>`;
      bodyEl.querySelectorAll('.retry-record').forEach(b=>b.onclick=async()=>{
        b.disabled=true;b.textContent='重试中…';
        try{await action('/notifications/'+b.dataset.id+'/retry','POST',{});toast('已加入重试队列','success');await load()}catch(e){b.disabled=false;b.textContent='重试';toast('重试失败：'+e.message,'error')}
      });
    }catch(e){
      bodyEl.innerHTML=`<div class="error" role="alert">加载推送记录失败：${esc(e.message)} <button type="button" class="secondary retry-load">重试</button></div>`;
      bodyEl.querySelector('.retry-load')?.addEventListener('click',load);
    }
  };
  load();
}
