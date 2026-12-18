// The dashboard opens on the things a person has to act on today: a status
// strip with plain fixes, mutually exclusive summary cards, the attention
// list, this month's renewal sheet and two drill-down charts.
async function dashboard(){
  const x=await pageData('/dashboard');if(!x)return;
  const s=x.summary||{};
  const attention=Array.isArray(x.attention)?x.attention:[];
  const month=String(s.today||'').slice(0,7);
  const cards=[
    ['overdue','已过期',s.overdue,'已超过维保到期日，需优先处理','red'],
    ['due30','30 天内到期',s.due_30_days,'含今天到 30 天内到期','warn'],
    ['due31_90','31–90 天内到期',s.due_31_90_days,'再晚一些也要提前安排','info'],
    ['safe','90 天以后到期',s.safe,'当前比较安全','ok'],
  ];
  shell(`<div class="dash-head"><div><h1>今天要关注的事</h1><p class="page-sub">今天是 ${esc(s.today||'')}（${esc(s.timezone||'')}）· 打开页面先看这一屏，不用翻表格也能知道下一步做什么。</p></div></div>
  ${statusLightsPanel(x.system)}
  <div class="stats dash-stats">
    ${cards.map(([k,label,val,hint,tone])=>`<button class="stat tone-${tone} ${k}" data-filter="${k}"><span class="stat-label">${label}</span><strong>${val||0}</strong><span class="stat-hint">${hint}</span></button>`).join('')}
  </div>
  <p class="rules-line"><span class="rules-tag">怎么算的</span>${esc(s.rules||'按维保结束日与今天比较，四类互不重复；已续保和已下架单独统计。')}</p>
  <div class="dash-numbers">
    <span>设备总数 <b>${s.total||0}</b></span>
    <span>维保中 <b>${s.active_total||0}</b></span>
    <span>已续保 <b>${s.renewed||0}</b></span>
    <span>已下架 <b>${s.retired||0}</b></span>
    <span>本月到期 <b>${s.monthly_due||0}</b> 台</span>
    <span>本月预计续保金额 <b>${money(s.monthly_expected_amount||0)}</b></span>
  </div>
  <section class="panel attention-panel">
    <div class="panel-head"><div><h2>优先处理清单</h2><p class="muted">按“已过期 → 7 天内 → 30 天内 → 90 天内”的顺序自动排好，最多显示 ${esc(x.attention_limit||attention.length)} 条。</p></div><span class="muted">共 ${attention.length} 条</span></div>
    ${attentionList(attention)}
  </section>
  <section class="panel monthly-panel">
    <div class="panel-head"><div><h2>本月续保清单 · ${esc(month)}</h2><p class="muted">本月到期 ${s.monthly_due||0} 台，预计续保金额 ${money(s.monthly_expected_amount||0)}。可以导出 Excel 发给同事，或直接打印带去见客户。</p></div>
      <div class="toolbar"><button id="monthlyView" class="secondary">查看清单</button><button id="monthlyExport">导出 Excel</button><button id="monthlyPrint" class="secondary">打印本月清单</button></div>
    </div>
  </section>
  <section class="panel filter-panel">
    <div class="toolbar">
      <label class="field grow">快速搜索<input id="search" placeholder="输入项目、客户、厂商、型号、SN 或负责人"></label>
      <div class="field-actions"><button id="filterBtn">查找设备</button><button class="secondary" id="filterClear">重置</button></div>
    </div>
    <details class="advanced-filter">
      <summary>更多筛选（项目、厂商、到期日期）</summary>
      <div class="toolbar">
        <label class="field">项目<select id="projectFilter"><option value="">全部项目</option><option value="none">单采（无项目）</option></select></label>
        <label class="field">厂商<input id="vendorFilter" placeholder="厂商名称"></label>
        <label class="field">到期从<input id="fromFilter" type="date"></label>
        <label class="field">到期至<input id="toFilter" type="date"></label>
      </div>
    </details>
  </section>
  <div id="dashResult" class="dash-result"><div class="empty">点击上方卡片或输入条件，查看对应的设备明细。</div></div>
  <div class="charts">
    <section class="panel"><h2>厂商设备占比</h2><p class="chart-conclusion" id="vendorConclusion"></p><div class="chart" id="vendorChart"></div></section>
    <section class="panel"><h2>未来 12 个月到期情况</h2><p class="chart-conclusion" id="monthlyConclusion"></p><div class="chart" id="monthlyChart"></div></section>
  </div>`);
  const projects=(await api('/projects')).data||[];
  const select=document.querySelector('#projectFilter');
  select.innerHTML+=projects.map(p=>`<option value="${p.id}">${esc(p.name)}</option>`).join('');
  const readFilters=()=>({q:document.querySelector('#search').value.trim(),project_id:select.value,vendor:document.querySelector('#vendorFilter').value.trim(),from:document.querySelector('#fromFilter').value,to:document.querySelector('#toFilter').value});
  document.querySelectorAll('[data-filter]').forEach(b=>b.onclick=()=>loadDash({bucket:b.dataset.filter}));
  document.querySelector('#filterBtn').onclick=()=>loadDash(readFilters());
  document.querySelector('#filterClear').onclick=()=>{document.querySelector('#search').value='';select.value='';document.querySelector('#vendorFilter').value='';document.querySelector('#fromFilter').value='';document.querySelector('#toFilter').value='';loadDash({bucket:'overdue'});document.querySelector('#dashResult')?.scrollIntoView({behavior:'smooth',block:'nearest'})};
  document.querySelector('#search')?.addEventListener('keydown',e=>{if(e.key==='Enter')loadDash(readFilters())});
  document.querySelectorAll('.fix-btn').forEach(b=>b.onclick=()=>goPage(b.dataset.goPage||'logs',b.dataset.goSection||''));
  document.querySelector('#monthlyView').onclick=()=>showMonthlyList();
  document.querySelector('#monthlyExport').onclick=()=>download('/renewals/monthly.xlsx');
  document.querySelector('#monthlyPrint').onclick=()=>printMonthlyList();
  wireAttention(attention);
  renderCharts(x,{
    onVendor:v=>{const f={vendor:v};document.querySelector('#vendorFilter').value=v;loadDash(f);scrollDashResult()},
    onMonth:m=>{const from=m+'-01',to=monthEnd(m);document.querySelector('#fromFilter').value=from;document.querySelector('#toFilter').value=to;loadDash({bucket:'active',from,to});scrollDashResult()}
  });
}

function scrollDashResult(){setTimeout(()=>document.querySelector('#dashResult')?.scrollIntoView({behavior:'smooth',block:'nearest'}),40)}

function statusLightsPanel(system){
  if(!system||!Array.isArray(system.lights))return '';
  const levelText={green:'运行正常',yellow:'需要留意',red:'需要立即处理'};
  const lightText={green:'正常',yellow:'注意',red:'异常'};
  const overall=system.overall||'yellow';
  return `<section class="panel status-panel overall-${overall}">
    <div class="panel-head"><div><h2>系统状态</h2><p class="muted">红黄绿灯一眼看清哪里需要处理，每个提醒都带修复入口。</p></div><span class="overall-pill level-${overall}">${levelText[overall]||levelText.yellow}</span></div>
    <div class="lights-grid">${system.lights.map(l=>`<div class="light-card level-${esc(l.level||'yellow')}">
      <div class="light-head"><span class="light-dot" aria-hidden="true"></span><strong>${esc(l.label||'')}</strong><span class="badge">${lightText[l.level]||'注意'}</span></div>
      <p><b>${esc(l.title||'')}</b></p><p class="muted small">${esc(l.message||'')}</p>
      ${l.fix?`<button type="button" class="secondary fix-btn" data-go-page="${esc(l.fix.page||'')}" data-go-section="${esc(l.fix.section||'')}">${esc(l.fix.label||'去处理')}</button>`:''}
    </div>`).join('')}</div>
  </section>`;
}

function attentionList(items){
  if(!items.length)return '<div class="empty">最近 90 天内没有需要催办的设备，可以先休息一下。</div>';
  const admin=state.user&&state.user.role==='admin';
  return `<div class="attention-list">${items.map((it,i)=>{
    const f=it.followup;
    const stageTone=it.stage==='overdue'?'red':it.stage==='due7'?'warn':it.stage==='due30'?'warn':'info';
    return `<article class="attention-card level-${stageTone}" data-attention-id="${it.id}">
      <div class="attention-priority">${i+1}</div>
      <div class="attention-main">
        <div class="attention-title"><strong>${esc(it.project||'单采设备')}</strong>${it.customer?`<span class="muted">· ${esc(it.customer)}</span>`:''}<span class="badge stage-${stageTone}">${esc(it.stage_label||daysText(it.remaining_days))}</span></div>
        <p class="attention-device">${esc(it.vendor||'')} ${esc(it.model||'')}${it.serial_number?` · SN ${esc(it.serial_number)}`:''}</p>
        <div class="attention-meta">
          <span>到期日 <b>${esc(it.maintenance_end||'')}</b></span>
          <span>${daysTag(it.remaining_days)}</span>
          <span>负责人 <b>${esc(it.owner||'未指定')}</b></span>
          <span>跟进 ${f?followupBadge(f):'<span class="badge followup-not_contacted">未联系</span>'}${f&&f.next_follow_up?` · 下次 ${esc(f.next_follow_up)}`:''}</span>
          ${it.contact?`<span>联系人 <b>${esc(it.contact)}</b>${it.customer_phone?` · ${esc(it.customer_phone)}`:''}</span>`:''}
        </div>
      </div>
      <div class="attention-actions">
        <button type="button" class="secondary chase-btn" data-id="${it.id}">复制催办话术</button>
        ${admin?`<button type="button" class="secondary followup-btn" data-id="${it.id}">记录跟进</button>`:''}
        <button type="button" class="link-btn bucket-btn" data-bucket="${it.stage==='overdue'?'overdue':it.stage==='due90'?'due31_90':'due30'}">查看同类</button>
      </div>
    </article>`;
  }).join('')}</div>`;
}

function wireAttention(items){
  const find=id=>items.find(x=>String(x.id)===String(id));
  document.querySelectorAll('.chase-btn').forEach(b=>b.onclick=()=>{
    const it=find(b.dataset.id);if(!it)return;
    copyText(it.chase_script||'').then(ok=>{if(ok)toast('催办话术已复制，可以直接粘贴发送','success');else showChaseScript(it)}).catch(()=>showChaseScript(it));
  });
  document.querySelectorAll('.followup-btn').forEach(b=>b.onclick=()=>{const it=find(b.dataset.id);if(it)openFollowupModal(it)});
  document.querySelectorAll('.bucket-btn').forEach(b=>b.onclick=()=>{loadDash({bucket:b.dataset.bucket});scrollDashResult()});
}

function showChaseScript(it){
  const wrap=document.createElement('div');wrap.className='modal-backdrop';
  wrap.innerHTML=`<section class="modal"><h2>催办话术</h2><p class="muted small">复制下面的话术发给客户或同事：</p><textarea class="script-box" rows="5" readonly>${esc(it.chase_script||'')}</textarea><div class="actions"><button type="button" class="secondary cancel">关闭</button><button type="button" class="copy-script">复制</button></div></section>`;
  document.body.append(wrap);
  wrap.querySelector('.cancel').onclick=()=>wrap.remove();
  wrap.querySelector('.copy-script').onclick=()=>{const ta=wrap.querySelector('textarea');ta.select();const ok=legacyCopy(ta.value);toast(ok?'已复制':'复制失败，请手动复制','success');if(ok)wrap.remove()};
}

async function loadDash(filters){
  const clean=Object.fromEntries(Object.entries(filters||{}).filter(([,v])=>v!==''&&v!==undefined&&v!==null));
  if(!clean.bucket&&!clean.q&&!clean.project_id&&!clean.vendor&&!clean.from&&!clean.to)clean.bucket='overdue';
  const p=new URLSearchParams(clean);
  let xs;
  try{const out=await api('/devices?'+p);xs=Array.isArray(out.data)?out.data:(out.data.items||[])}catch(e){toast(e.message,'error');return}
  document.querySelectorAll('[data-filter]').forEach(b=>b.classList.toggle('on',b.dataset.filter===clean.bucket));
  const names={overdue:'已过期的设备',due30:'30 天内到期的设备',due31_90:'31–90 天内到期的设备',safe:'90 天以后到期的设备',active:'维保中的设备'};
  const label=names[clean.bucket]||((clean.q||clean.project_id||clean.vendor||clean.from||clean.to)?'筛选结果':'设备明细');
  const box=document.querySelector('#dashResult');if(!box)return;
  const admin=state.user&&state.user.role==='admin';
  box.innerHTML=`<section class="panel result-panel"><div class="result-head"><div><h2>${esc(label)}</h2><span class="muted">共 ${xs.length} 台</span></div>${admin?'<button type="button" class="secondary" id="resultExport">去设备管理导出/分页</button>':''}</div>`+(xs.length?`<div class="table-wrap"><table class="result-table"><thead><tr><th>项目 / 客户</th><th>设备</th><th>到期日</th><th>剩余</th><th>负责人</th><th>跟进</th>${admin?'<th>操作</th>':''}</tr></thead><tbody>${xs.map(d=>`<tr>
    <td data-label="项目 / 客户">${projectLabel(d)}<div class="muted small">${esc(d.customer||'')}</div></td>
    <td data-label="设备">${esc(d.vendor)} ${esc(d.model)}<div class="muted small">SN ${esc(d.serial_number)}</div></td>
    <td data-label="到期日">${esc(d.maintenance_end)}</td>
    <td data-label="剩余">${daysTag(d.remaining_days)}</td>
    <td data-label="负责人">${esc((d.project_info&&d.project_info.owner)||d.owner||'未指定')}</td>
    <td data-label="跟进">${d.followup?followupBadge(d.followup):followupBadge(null)}</td>
    ${admin?`<td data-label="操作"><button type="button" class="secondary dash-followup" data-id="${d.id}">记录跟进</button></td>`:''}
  </tr>`).join('')}</tbody></table></div>`:'<div class="empty">没有符合条件的设备</div>')+'</section>';
  box.querySelector('#resultExport')?.addEventListener('click',()=>goPage('devices'));
  box.querySelectorAll('.dash-followup').forEach(b=>b.onclick=()=>{const d=xs.find(it=>String(it.id)===String(b.dataset.id));if(d)openFollowupModal(d)});
}

function monthEnd(month){
  const [y,m]=month.split('-').map(Number);
  const last=new Date(y,m,0).getDate();
  return `${month}-${String(last).padStart(2,'0')}`;
}

function renderCharts(x,handlers={}){
  const colors=['#197d77','#d39837','#557d95','#ae5260','#7c8c51','#7765a0','#4f7f7c','#a06a3d'];
  const vendors=x.vendors||[];
  const v=document.querySelector('#vendorChart');
  if(v){v.innerHTML=donutChart(vendors,colors);v.querySelectorAll('[data-vendor]').forEach(el=>el.onclick=()=>handlers.onVendor&&handlers.onVendor(el.dataset.vendor));}
  const vc=document.querySelector('#vendorConclusion');
  if(vc){if(vendors.length){const top=vendors[0];vc.textContent=`在保设备中 ${top.name||'未填写厂商'} 最多，共 ${top.count} 台（${Math.round(top.count/Math.max(1,vendors.reduce((a,b)=>a+b.count,0))*100)}%）；点击图例可筛选该厂商。`}else vc.textContent='暂无在保设备。'}
  const monthly=x.monthly||[];
  const m=document.querySelector('#monthlyChart');
  if(m){m.innerHTML=barChart(monthly);m.querySelectorAll('[data-month]').forEach(el=>{
    const go=()=>handlers.onMonth&&handlers.onMonth(el.dataset.month);
    el.onclick=go;el.onkeydown=e=>{if(e.key==='Enter'||e.key===' '){e.preventDefault();go()}};
  });}
  const mc=document.querySelector('#monthlyConclusion');
  if(mc){const total=monthly.reduce((a,b)=>a+Number(b.count||0),0);if(total){const peak=monthly.reduce((a,b)=>Number(b.count||0)>Number(a.count||0)?b:a,monthly[0]);mc.textContent=`未来 12 个月共有 ${total} 台设备到期，到期最多的是 ${peak.month}（${peak.count} 台）。点击柱子可查看当月清单。`}else mc.textContent='未来 12 个月暂无到期设备。'}
}

function donutChart(items,colors){
  const total=items.reduce((a,b)=>a+b.count,0);if(!total)return '<div class="empty">暂无设备</div>';
  const R=54,C=2*Math.PI*R;let offset=0;
  const segs=items.map((v,i)=>{const len=v.count/total*C;const s=`<circle cx="70" cy="70" r="${R}" fill="none" stroke="${colors[i%colors.length]}" stroke-width="24" stroke-dasharray="${len} ${C-len}" stroke-dashoffset="${-offset}" transform="rotate(-90 70 70)"></circle>`;offset+=len;return s}).join('');
  const legend=items.map((v,i)=>`<li><button type="button" class="legend-btn" data-vendor="${esc(v.vendor||v.name||'')}"><i style="background:${colors[i%colors.length]}"></i><span>${esc(v.name||'未填写')}</span><b>${v.count}</b><em>${Math.round(v.count/total*100)}%</em></button></li>`).join('');
  return `<div class="donut"><svg viewBox="0 0 140 140" role="img" aria-label="厂商设备占比"><circle cx="70" cy="70" r="${R}" fill="none" stroke="#f1f5f6" stroke-width="24"></circle>${segs}<text x="70" y="66" text-anchor="middle" class="donut-total">${total}</text><text x="70" y="84" text-anchor="middle" class="donut-cap">台设备</text></svg><ul class="legend">${legend}</ul></div>`;
}

function barChart(items){
  if(!items.length)return '<div class="empty">还没有即将到期的设备</div>';
  const max=Math.max(...items.map(v=>v.count),1);const top=14,plot=170,bottom=28,h=top+plot+bottom,step=66,left=44,w=Math.max(320,left+items.length*step+8);
  const lines=[0,.25,.5,.75,1].map(f=>{const y=top+plot-plot*f;return `<line x1="${left}" y1="${y}" x2="${w-8}" y2="${y}" class="grid"></line><text x="${left-10}" y="${y+4}" text-anchor="end" class="axis">${Math.round(max*f)}</text>`}).join('');
  const bars=items.map((v,i)=>{const bh=Math.max(4,plot*v.count/max),x=left+i*step+14,y=top+plot-bh;return `<g class="bar-hit" data-month="${esc(v.month)}" role="button" tabindex="0" aria-label="${esc(v.month)} 到期 ${v.count} 台"><rect x="${x}" y="${y}" width="28" height="${bh}" rx="4" class="bar"></rect><text x="${x+14}" y="${Math.max(11,y-7)}" text-anchor="middle" class="value">${v.count}</text><text x="${x+14}" y="${h-9}" text-anchor="middle" class="axis">${esc(String(v.month).slice(5))} 月</text></g>`}).join('');
  return `<svg viewBox="0 0 ${w} ${h}" class="bars" role="img" aria-label="按月到期设备">${lines}${bars}</svg>`;
}

function renewalTableHTML(list){
  const admin=state.user&&state.user.role==='admin';
  const items=list.items||[];
  if(!items.length)return '<div class="empty">本月没有到期的设备</div>';
  return `<div class="table-wrap"><table><thead><tr><th>序号</th><th>项目 / 客户</th><th>设备</th><th>SN</th><th>到期日</th><th>剩余</th><th>负责人</th><th>跟进</th>${admin?'<th>预计金额</th><th>备注</th>':''}</tr></thead><tbody>${items.map((it,i)=>`<tr><td>${i+1}</td><td>${esc(it.project||'单采')}${it.customer?`<div class="muted small">${esc(it.customer)}</div>`:''}</td><td>${esc(it.vendor)} ${esc(it.model)}</td><td>${esc(it.serial_number)}</td><td>${esc(it.maintenance_end)}</td><td>${daysTag(it.remaining_days)}</td><td>${esc(it.owner||'')}</td><td>${esc(it.followup_label||'')}</td>${admin?`<td>${money(it.estimated_amount||0)}</td><td>${esc(it.note||'')}</td>`:''}</tr>`).join('')}</tbody></table></div>`;
}

async function fetchMonthlyList(){
  try{return (await api('/renewals/monthly')).data}catch(e){toast(e.message,'error');return null}
}

async function showMonthlyList(){
  const list=await fetchMonthlyList();if(!list)return;
  const wrap=document.createElement('div');wrap.className='modal-backdrop';
  wrap.innerHTML=`<section class="modal modal-wide"><h2>${esc(list.label||'本月续保清单')}</h2><p class="muted">共 ${list.count||0} 台，预计续保金额 ${money(list.expected_amount||0)}</p>${renewalTableHTML(list)}<div class="actions"><button type="button" class="secondary cancel">关闭</button><button type="button" class="secondary monthly-export-modal">导出 Excel</button><button type="button" class="monthly-print-modal">打印</button></div></section>`;
  document.body.append(wrap);
  wrap.querySelector('.cancel').onclick=()=>wrap.remove();
  wrap.querySelector('.monthly-export-modal').onclick=()=>download('/renewals/monthly.xlsx');
  wrap.querySelector('.monthly-print-modal').onclick=()=>printMonthlyList(list);
}

async function printMonthlyList(existing){
  const list=existing||await fetchMonthlyList();if(!list)return;
  printNode(renewalTableHTML(list),`${list.label||'本月续保清单'}（共 ${list.count||0} 台，预计 ${money(list.expected_amount||0)}）`);
}
