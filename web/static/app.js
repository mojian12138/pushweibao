const app=document.querySelector('#app');
let state={user:null,csrf:'',page:'dashboard',filter:{},notificationTab:'strategies',strategyPreviewOpen:{},templateQuery:{q:'',kind:'',source:''}};
const esc=s=>String(s??'').replace(/[&<>"']/g,c=>({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));

// Toast messages replace blocking alert dialogs: a result or an error shows
// in the corner, can be dismissed, and never freezes the page.
function toast(message,type='info',opts={}){
  let root=document.querySelector('#toastRoot');
  if(!root){root=document.createElement('div');root.id='toastRoot';root.className='toast-root';root.setAttribute('role','status');root.setAttribute('aria-live','polite');root.setAttribute('aria-atomic','false');document.body.append(root)}
  const node=document.createElement('div');
  node.className='toast toast-'+type;
  node.setAttribute('role',type==='error'?'alert':'status');
  const icon=type==='success'?'✓':type==='error'?'!':type==='warning'?'⚠':'i';
  node.innerHTML=`<span class="toast-icon" aria-hidden="true">${icon}</span><div class="toast-body"><p>${esc(message)}</p>${opts.actionLabel?`<button type="button" class="link-btn toast-action">${esc(opts.actionLabel)}</button>`:''}</div><button type="button" class="toast-close" aria-label="关闭提示">×</button>`;
  const close=()=>{if(!node.isConnected)return;node.classList.add('toast-leaving');setTimeout(()=>node.remove(),160)};
  node.querySelector('.toast-close').onclick=close;
  if(opts.actionLabel&&opts.onAction){node.querySelector('.toast-action').onclick=()=>{close();opts.onAction()}}
  root.append(node);
  const ms=opts.duration??(type==='error'?7000:type==='warning'?6000:3500);
  if(ms>0)setTimeout(close,ms);
  return node;
}

// confirmDialog is a keyboard-accessible replacement for native browser
// confirmations, used for disable/delete/reset before an action runs.
function confirmDialog({title='请确认',message='',html='',confirmText='确定',cancelText='取消',danger=false}={}){
  return new Promise(resolve=>{
    const wrap=document.createElement('div');
    wrap.className='modal-backdrop confirm-backdrop';
    wrap.innerHTML=`<section class="modal confirm-modal" role="alertdialog" aria-modal="true" aria-labelledby="confirmTitle">
      <h2 id="confirmTitle">${esc(title)}</h2>
      <div class="confirm-message">${html||`<p>${esc(message)}</p>`}</div>
      <div class="actions confirm-actions">
        <button type="button" class="secondary confirm-cancel">${esc(cancelText)}</button>
        <button type="button" class="${danger?'danger':''} confirm-ok">${esc(confirmText)}</button>
      </div>
    </section>`;
    let done=false;
    const finish=v=>{if(done)return;done=true;wrap.remove();resolve(v)};
    wrap._onClose=()=>finish(false);
    document.body.append(wrap);
    wrap.querySelector('.confirm-cancel').onclick=()=>finish(false);
    wrap.querySelector('.confirm-ok').onclick=()=>finish(true);
    wrap.addEventListener('mousedown',e=>{if(e.target===wrap)finish(false)});
    setTimeout(()=>wrap.querySelector('.confirm-cancel')?.focus(),0);
  });
}

// Modal accessibility: role/aria labels, focus lock, Esc to close and focus
// restoration for every dialog on the page, including the older editors that
// still append .modal-backdrop directly.
const FOCUSABLE='a[href],button:not([disabled]),input:not([disabled]),select:not([disabled]),textarea:not([disabled]),[tabindex]:not([tabindex="-1"])';
let focusBeforeModal=null;
function modalStack(){return [...document.querySelectorAll('.modal-backdrop')].filter(el=>el.isConnected)}
function topModal(){const list=modalStack();return list[list.length-1]||null}
function focusableIn(root){return [...root.querySelectorAll(FOCUSABLE)].filter(el=>!el.hidden&&el.offsetParent!==null&&!el.closest('[hidden]'))}
function enhanceModal(wrap){
  if(!wrap||!wrap.classList.contains('modal-backdrop')||wrap.dataset.modalEnhanced)return;
  wrap.dataset.modalEnhanced='1';
  const box=wrap.querySelector('.modal');
  if(box){
    box.setAttribute('role',box.getAttribute('role')||'dialog');
    box.setAttribute('aria-modal','true');
    const heading=box.querySelector('h1,h2,h3');
    if(heading){if(!heading.id)heading.id='modalTitle'+(++enhanceModal.seq);box.setAttribute('aria-labelledby',heading.id)}
    if(!box.hasAttribute('tabindex'))box.setAttribute('tabindex','-1');
  }
  setTimeout(()=>{
    if(!wrap.isConnected)return;
    const target=wrap.querySelector('[autofocus]')||focusableIn(box||wrap)[0]||box||wrap;
    if(target&&target.focus)target.focus();
  },0);
}
enhanceModal.seq=0;
const modalObserver=new MutationObserver(muts=>{
  for(const m of muts){
    for(const n of m.addedNodes){
      if(n.nodeType!==1)continue;
      if(n.classList.contains('modal-backdrop'))enhanceModal(n);
      else n.querySelectorAll?.('.modal-backdrop').forEach(enhanceModal);
    }
  }
  const empty=modalStack().length===0;
  if(empty&&focusBeforeModal&&focusBeforeModal.isConnected){const f=focusBeforeModal;focusBeforeModal=null;setTimeout(()=>f.focus?.(),0)}
});
document.addEventListener('focusin',e=>{
  const active=topModal();
  if(!active)return;
  if(active.contains(e.target))return;
  if(active.dataset.modalEnhanced||active.querySelector('.modal')){const f=focusableIn(active)[0]||active.querySelector('.modal');f?.focus?.()}
},true);
document.addEventListener('keydown',e=>{
  const active=topModal();
  if(!active)return;
  if(e.key==='Escape'){
    e.preventDefault();
    if(active._locked)return;
    if(typeof active._onClose==='function')active._onClose();else active.remove();
    return;
  }
  if(e.key==='Tab'){
    const list=focusableIn(active);
    if(!list.length){e.preventDefault();active.querySelector('.modal')?.focus?.();return}
    const first=list[0],last=list[list.length-1];
    if(!active.contains(document.activeElement)){e.preventDefault();(e.shiftKey?last:first).focus()}
    else if(e.shiftKey&&document.activeElement===first){e.preventDefault();last.focus()}
    else if(!e.shiftKey&&document.activeElement===last){e.preventDefault();first.focus()}
  }
});
modalObserver.observe(document.body,{childList:true});
const origAppend=Document.prototype.appendChild;
// Remember the opener when the first dialog opens; observer restoration below
// uses the element focused right before a dialog appears.
document.addEventListener('click',e=>{if(!topModal()&&e.target.closest?.('button,.link-btn'))focusBeforeModal=e.target.closest('button,.link-btn')},true);

async function api(path,opts={}){
  const headers={'Content-Type':'application/json',...(opts.headers||{})};
  if(state.csrf)headers['X-CSRF-Token']=state.csrf;
  const res=await fetch('/api'+path,{...opts,headers,credentials:'same-origin'});
  if(!res.ok&&res.headers.get('content-type')?.includes('json')){
    const x=await res.json();
    const err=Error(x.error?.message||'请求失败');err.status=res.status;err.code=x.error?.code;
    if(res.status===401&&path!=='/login'){
      state.user=null;
      if(typeof render==='function')render();
      toast('登录已失效，请重新登录','warning',{duration:6000});
    }
    throw err;
  }
  if(!res.ok)throw Error('请求失败：'+res.status);
  return res.headers.get('content-type')?.includes('json')?res.json():res.blob();
}
function shell(content){app.innerHTML=`<div class="shell"><aside class="sidebar"><div class="brand">维保提醒</div><nav class="nav">${[['dashboard','看板'],['devices','设备管理'],['strategies','通知策略'],...(state.user.role==='admin'?[['logs','系统日志'],['settings','系统设置']]:[])].map(([id,label])=>`<button data-page="${id}" class="${state.page===id?'active':''}">${label}</button>`).join('')}</nav></aside><section class="content"><header class="topbar"><span>${esc(state.user.username)} · ${state.user.role==='admin'?'管理员':'只读'}</span><button id="logout" class="secondary">退出</button></header><main class="page">${content}</main></section></div>`;app.querySelectorAll('[data-page]').forEach(b=>b.onclick=()=>{state.page=b.dataset.page;render()});app.querySelector('#logout').onclick=async()=>{try{await api('/logout',{method:'POST'})}catch{}state.user=null;render()}}
function login(){app.innerHTML=`<section class="login"><h1>维保提醒系统</h1><form id="loginForm" class="form"><label>账号<input name="username" autocomplete="username" required></label><label>密码<input name="password" type="password" autocomplete="current-password" required></label><div id="loginError" class="error" hidden></div><button>登录</button></form></section>`;app.querySelector('#loginForm').onsubmit=async e=>{e.preventDefault();const f=new FormData(e.currentTarget);try{const r=await fetch('/api/login',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(Object.fromEntries(f))});const x=await r.json();if(!r.ok)throw Error(x.error?.message||'登录失败');state.user=x.data;state.csrf=x.data.csrf_token;render()}catch(err){const n=app.querySelector('#loginError');n.textContent=err.message;n.hidden=false}}}
function modal(title,fields,initial={},submit){const wrap=document.createElement('div');wrap.className='modal-backdrop';wrap.innerHTML=`<section class="modal"><h2>${title}</h2><form class="form-grid">${fields.map(f=>`<label class="${f.wide?'span-2':''}">${f.label}${f.type==='select'?`<select name="${f.name}">${f.options.map(o=>`<option value="${o[0]}">${o[1]}</option>`).join('')}</select>`:f.type==='textarea'?`<textarea name="${f.name}" rows="3"></textarea>`:`<input name="${f.name}" type="${f.type||'text'}" ${f.required?'required':''} ${f.min!==undefined?`min="${f.min}"`:''}>`}</label>`).join('')}<div class="span-2 error" hidden></div><div class="span-2 actions"><button type="button" class="secondary cancel">取消</button><button>保存</button></div></form></section>`;document.body.append(wrap);const form=wrap.querySelector('form');for(const f of fields){const x=form.elements[f.name];if(!x)continue;if(initial[f.name]!==undefined)x.value=initial[f.name]}wrap.querySelector('.cancel').onclick=()=>wrap.remove();form.onsubmit=async e=>{e.preventDefault();const out={};for(const f of fields){let v=form.elements[f.name]?.value;if(f.number)v=Number(v);out[f.name]=v}try{await submit(out);wrap.remove();render()}catch(err){const box=form.querySelector('.error');box.textContent=err.message;box.hidden=false}}}
const action=(path,method,data)=>api(path,{method,body:JSON.stringify(data)});async function pageData(path){const el=document.querySelector('.page')||app;el.innerHTML='<div class="loading">正在加载…</div>';try{return (await api(path)).data}catch(e){el.innerHTML=`<div class="error">${esc(e.message)} <button class="secondary" onclick="render()">重试</button></div>`;throw e}}
// The dashboard: the counts, a filter row, the devices the filter picked and
// two charts.
//
// The charts are svg. A canvas is stretched by css, which turns a circle into
// an ellipse and the text into mush; an svg keeps its own proportions at any
// width.
async function dashboard(){const x=await pageData('/dashboard');if(!x)return;const cards=[['已过期',x.expired,'expired','已超过维保到期日'],['30天内到期',x.within_30_days,'soon30','30 天内需要续保'],['90天内到期',x.within_90_days,'soon90','90 天内需要续保'],['维保中',x.maintenance_active,'active','当前在保设备']];shell(`<h1>看板</h1><div class="stats">${cards.map(([n,v,k,hint])=>`<button class="stat ${k}" data-filter="${k}"><span class="stat-label">${n}</span><strong>${v||0}</strong><span class="stat-hint">${hint}</span></button>`).join('')}</div><section class="panel filter-panel"><div class="toolbar"><label class="field grow">搜索<input id="search" placeholder="项目、客户、厂商、型号或 SN"></label><label class="field">项目<select id="projectFilter"><option value="">全部项目</option><option value="none">单采（无项目）</option></select></label><label class="field">厂商<input id="vendorFilter" placeholder="厂商名称"></label><label class="field">到期从<input id="fromFilter" type="date"></label><label class="field">到期至<input id="toFilter" type="date"></label><div class="field-actions"><button id="filterBtn">筛选设备</button><button class="secondary" id="filterClear">重置</button></div></div></section><div id="dashTable" class="dash-result"><div class="empty">选择上方卡片，或填写条件后筛选设备</div></div><div class="charts"><section class="panel"><h2>厂商设备占比</h2><div class="chart" id="vendorChart"></div></section><section class="panel"><h2>按月到期设备</h2><div class="chart" id="monthlyChart"></div></section></div>`);const projects=(await api('/projects')).data;const select=document.querySelector('#projectFilter');select.innerHTML+=[...projects].map(p=>`<option value="${p.id}">${esc(p.name)}</option>`).join('');const readFilters=()=>({q:document.querySelector('#search').value,project_id:select.value,vendor:document.querySelector('#vendorFilter').value,from:document.querySelector('#fromFilter').value,to:document.querySelector('#toFilter').value});document.querySelectorAll('[data-filter]').forEach(b=>b.onclick=()=>loadDash({bucket:b.dataset.filter}));document.querySelector('#filterBtn').onclick=()=>loadDash(readFilters());document.querySelector('#filterClear').onclick=()=>{document.querySelector('#search').value='';select.value='';document.querySelector('#vendorFilter').value='';document.querySelector('#fromFilter').value='';document.querySelector('#toFilter').value='';loadDash({bucket:'active'})};renderCharts(x);
// The page opens on the devices that are in maintenance, so that the table
// under the cards has something in it instead of a hint.
loadDash({bucket:'active'})}

// loadDash fills the table with the devices the filter picked and marks the
// card that is being shown.
async function loadDash(filters){const p=new URLSearchParams(Object.entries(filters).filter(([,v])=>v));const xs=(await api('/devices?'+p)).data;document.querySelectorAll('[data-filter]').forEach(b=>b.classList.toggle('on',b.dataset.filter===filters.bucket));const names={expired:'已过期的设备',soon30:'30 天内到期的设备',soon90:'90 天内到期的设备',active:'维保中的设备'};const label=names[filters.bucket]||(['q','project_id','vendor','from','to'].some(k=>filters[k])?'筛选结果':'全部设备');const box=document.querySelector('#dashTable');if(!box)return;box.innerHTML=`<div class="result-head"><span>${esc(label)}</span><span class="muted">${xs.length} 台</span></div>`+(xs.length?table(['项目','客户','厂商','型号','SN','到期日','剩余天数','状态'],xs.map(d=>[projectLabel(d),esc(d.customer),esc(d.vendor),esc(d.model),esc(d.serial_number),esc(d.maintenance_end),daysTag(d.remaining_days),status(d.status)])):'<div class="empty">没有符合条件的设备</div>')}

// daysTag colours the days that are left, so that a device close to expiry
// stands out in the table.
function daysTag(n){n=Number(n);return `<span class="badge ${n<0?'bad':n<=30?'warn':''}">${n} 天</span>`}

// renderCharts draws the two charts of the dashboard.
function renderCharts(x){const colors=['#197d77','#d39837','#557d95','#ae5260','#7c8c51','#7765a0','#4f7f7c','#a06a3d'];const v=document.querySelector('#vendorChart');if(v)v.innerHTML=donutChart(x.vendors||[],colors);const m=document.querySelector('#monthlyChart');if(m)m.innerHTML=barChart(x.monthly||[])}

// donutChart is the share of the vendors as a ring with a legend beside it.
// The ring is drawn with dashes on one circle, so the shape is a circle at
// every width.
function donutChart(items,colors){const total=items.reduce((a,b)=>a+b.count,0);if(!total)return '<div class="empty">暂无设备</div>';const R=54,C=2*Math.PI*R;let offset=0;const segs=items.map((v,i)=>{const len=v.count/total*C;const s=`<circle cx="70" cy="70" r="${R}" fill="none" stroke="${colors[i%colors.length]}" stroke-width="24" stroke-dasharray="${len} ${C-len}" stroke-dashoffset="${-offset}" transform="rotate(-90 70 70)"></circle>`;offset+=len;return s}).join('');const legend=items.map((v,i)=>`<li><i style="background:${colors[i%colors.length]}"></i><span>${esc(v.name||'未填写')}</span><b>${v.count}</b><em>${Math.round(v.count/total*100)}%</em></li>`).join('');return `<div class="donut"><svg viewBox="0 0 140 140" role="img" aria-label="厂商设备占比"><circle cx="70" cy="70" r="${R}" fill="none" stroke="#f1f5f6" stroke-width="24"></circle>${segs}<text x="70" y="66" text-anchor="middle" class="donut-total">${total}</text><text x="70" y="84" text-anchor="middle" class="donut-cap">台设备</text></svg><ul class="legend">${legend}</ul></div>`}

// barChart is the devices that expire in each month, with a line per quarter
// of the scale so that the height of a bar can be read.
function barChart(items){if(!items.length)return '<div class="empty">还没有即将到期的设备</div>';const max=Math.max(...items.map(v=>v.count),1);const top=14,plot=170,bottom=28,h=top+plot+bottom,step=66,left=44,w=Math.max(320,left+items.length*step+8);const lines=[0,.25,.5,.75,1].map(f=>{const y=top+plot-plot*f;return `<line x1="${left}" y1="${y}" x2="${w-8}" y2="${y}" class="grid"></line><text x="${left-10}" y="${y+4}" text-anchor="end" class="axis">${Math.round(max*f)}</text>`}).join('');const bars=items.map((v,i)=>{const bh=Math.max(4,plot*v.count/max),x=left+i*step+14,y=top+plot-bh;return `<rect x="${x}" y="${y}" width="28" height="${bh}" rx="4" class="bar"></rect><text x="${x+14}" y="${Math.max(11,y-7)}" text-anchor="middle" class="value">${v.count}</text><text x="${x+14}" y="${h-9}" text-anchor="middle" class="axis">${esc(v.month.slice(5))} 月</text>`}).join('');return `<svg viewBox="0 0 ${w} ${h}" class="bars" role="img" aria-label="按月到期设备">${lines}${bars}</svg>`}
function table(headers,rows){if(!rows.length)return '<div class="empty">暂无数据</div>';return `<div class="table-wrap"><table><thead><tr>${headers.map(x=>`<th>${x}</th>`).join('')}</tr></thead><tbody>${rows.map(r=>`<tr>${r.map(x=>`<td>${x??''}</td>`).join('')}</tr>`).join('')}</tbody></table></div>`}function status(s){const labels={active:'维保中',renewed:'已续保',retired:'已下架'};return `<span class="badge ${s==='retired'?'bad':s==='renewed'?'warn':''}">${labels[s]||s}</span>`}
function money(n){n=Number(n)||0;return '¥'+n.toLocaleString('zh-CN',{minimumFractionDigits:2,maximumFractionDigits:2})}
function projectLabel(d){return d.project?esc(d.project):'<span class="badge plain-badge">单采</span>'}
const PROJECT_FIELD_DEFS=[
  ['customer','客户名称','客户或最终用户名称'],
  ['contact','客户联系人','客户方联系人姓名'],
  ['customer_phone','客户联系方式','电话 / 手机 / 邮箱'],
  ['owner','本公司项目负责人','负责该项目的内部人员'],
  ['contract_no','项目合同号','项目维保合同编号'],
  ['partner_type','代理/集成商类型','例如：集成商、代理'],
  ['partner_company','代理/集成商公司','公司名称'],
  ['partner_contact','代理/集成商联系人','联系人姓名'],
  ['partner_phone','代理/集成商联系方式','电话 / 手机 / 邮箱'],
];
const PARTNER_TYPES=['集成商','代理','厂商直签','其他'];

function projectFieldGrid(prefix,values={}){
  const field=([name,label,placeholder])=>{
    const list=name==='partner_type'?' list="partnerTypeOptions" autocomplete="off"':'';
    return `<label>${label}<input name="${prefix}${name}" value="${esc(values[name]||'')}" placeholder="${placeholder}"${list}></label>`;
  };
  return `
    <div class="project-group-title">客户方信息</div>
    ${field(PROJECT_FIELD_DEFS[0])}${field(PROJECT_FIELD_DEFS[1])}${field(PROJECT_FIELD_DEFS[2])}
    <div class="project-group-title">我方项目与合同</div>
    ${field(PROJECT_FIELD_DEFS[3])}${field(PROJECT_FIELD_DEFS[4])}
    <div class="project-group-title">代理 / 集成商信息</div>
    ${field(PROJECT_FIELD_DEFS[5])}${field(PROJECT_FIELD_DEFS[6])}${field(PROJECT_FIELD_DEFS[7])}${field(PROJECT_FIELD_DEFS[8])}
    <div class="project-group-title">项目备注</div>
    <label class="span-2">项目备注<textarea name="${prefix}notes" rows="2" placeholder="合作范围、交付或开票注意事项等">${esc(values.notes||'')}</textarea></label>`;
}

function collectProjectFields(form,prefix){
  const info={};
  for(const [name] of PROJECT_FIELD_DEFS)info[name]=String(form.elements[prefix+name]?.value||'').trim();
  info.notes=String(form.elements[prefix+'notes']?.value||'').trim();
  return info;
}

function projectSummary(p){
  if(!p)return '<div class="empty">请选择一个已有项目</div>';
  const item=(label,val)=>`<div class="summary-item"><span>${label}</span><b class="${val?'':'muted'}">${val?esc(val):'未填写'}</b></div>`;
  return `<div class="summary-head"><b>${esc(p.name)}</b><span class="muted">引用已有项目的完整资料</span></div>
  <div class="summary-grid">
    <div class="summary-group"><h5>客户方</h5>${item('客户名称',p.customer)}${item('客户联系人',p.contact)}${item('客户联系方式',p.customer_phone)}</div>
    <div class="summary-group"><h5>我方项目与合同</h5>${item('项目负责人',p.owner)}${item('项目合同号',p.contract_no)}</div>
    <div class="summary-group"><h5>代理 / 集成商</h5>${item('类型',p.partner_type)}${item('公司',p.partner_company)}${item('联系人',p.partner_contact)}${item('联系方式',p.partner_phone)}</div>
    <div class="summary-group"><h5>项目备注</h5><div class="summary-item"><b class="${p.notes?'':'muted'}">${p.notes?esc(p.notes):'未填写'}</b></div></div>
  </div>`;
}

function projectInfoPanel(d){
  const p=d.project_info||{};
  const item=(label,val)=>`<div class="project-info-item"><span>${label}</span><b class="${val?'':'muted'}">${val?esc(val):'未填写'}</b></div>`;
  return `<div class="project-detail-grid">
    <div class="project-detail-group"><h4>客户方</h4>${item('客户名称',p.customer||d.customer)}${item('客户联系人',p.contact)}${item('客户联系方式',p.customer_phone)}</div>
    <div class="project-detail-group"><h4>我方项目与合同</h4>${item('项目负责人',p.owner)}${item('项目合同号',p.contract_no)}</div>
    <div class="project-detail-group"><h4>代理 / 集成商</h4>${item('类型',p.partner_type)}${item('公司',p.partner_company)}${item('联系人',p.partner_contact)}${item('联系方式',p.partner_phone)}</div>
    <div class="project-detail-group"><h4>项目备注</h4><p class="${p.notes?'':'muted'}">${p.notes?esc(p.notes):'未填写'}</p></div>
  </div>`;
}

function deviceTable(ds){
  const admin=state.user.role==='admin';
  const headers=['项目','厂商','型号','SN','维保开始','维保到期','剩余天数','维保次数','维保金额合计','负责人','状态',...(admin?['操作']:[])];
  const colCount=headers.length;
  if(!ds.length)return '<div class="empty">没有符合条件的设备</div>';
  const body=ds.map(d=>{
    const costs=Array.isArray(d.maintenance_costs)?d.maintenance_costs:[];
    const hasProject=Number(d.project_id)>0;
    const toggle=hasProject?`<button type="button" class="link-btn toggle-project-info" data-id="${d.id}" aria-expanded="false">项目信息 ▾</button>`:'';
    const actions=admin?`<td><span class="row-actions"><button class="secondary edit" data-id="${d.id}">编辑</button><button class="secondary testpush" data-id="${d.id}">测试推送</button><button class="danger del" data-id="${d.id}">删除</button></span></td>`:'';
    const row=`<tr class="device-row" data-device-id="${d.id}">
      <td class="project-cell"><div class="project-cell-inner">${projectLabel(d)}${toggle}</div></td>
      <td>${esc(d.vendor)}</td><td>${esc(d.model)}</td><td>${esc(d.serial_number)}</td>
      <td>${esc(d.maintenance_start)}</td><td>${esc(d.maintenance_end)}</td><td>${daysTag(d.remaining_days)}</td>
      <td>${costs.length} 次</td><td>${money(d.maintenance_total)}</td><td>${esc((d.project_info&&d.project_info.owner)||d.owner||'')}</td><td>${status(d.status)}</td>${actions}
    </tr>`;
    const detail=hasProject?`<tr class="project-detail-row" data-project-for="${d.id}" hidden><td colspan="${colCount}">${projectInfoPanel(d)}</td></tr>`:'';
    return row+detail;
  }).join('');
  return `<div class="table-wrap device-table-wrap"><table class="device-table"><thead><tr>${headers.map(h=>`<th>${h}</th>`).join('')}</tr></thead><tbody>${body}</tbody></table></div>`;
}

async function devices(){
  const st=state.deviceQuery||{};
  const params=new URLSearchParams(Object.entries(st).filter(([,v])=>v!==''&&v!==undefined&&v!==null));
  const ds=await pageData('/devices?'+params);if(!ds)return;
  const [psRes,optRes]=await Promise.all([api('/projects'),api('/device-options').catch(()=>({data:{vendors:[]}}))]);
  const ps=psRes.data||[];
  const vendors=(optRes.data&&optRes.data.vendors)||[];
  const active=ds.filter(d=>d.status==='active').length;
  const soon=ds.filter(d=>d.status==='active'&&Number(d.remaining_days)>=0&&Number(d.remaining_days)<=30).length;
  const expired=ds.filter(d=>d.status==='active'&&Number(d.remaining_days)<0).length;
  const totalAmount=ds.reduce((s,d)=>s+(Number(d.maintenance_total)||0),0);
  const bucket=st.bucket||'';
  const projectOptions=[`<option value="">全部项目</option>`,`<option value="none" ${st.project_id==='none'?'selected':''}>单采（无项目）</option>`,...ps.map(p=>`<option value="${p.id}" ${String(st.project_id)===String(p.id)?'selected':''}>${esc(p.name)}</option>`)].join('');
  shell(`<h1>设备管理</h1>
  <div class="stats device-stats">
    <div class="stat active"><span class="stat-label">当前结果</span><strong>${ds.length}</strong><span class="stat-hint">台设备${totalAmount?` · 维保合计 ${money(totalAmount)}`:''}</span></div>
    <button class="stat soon30 ${bucket==='active'?'on':''}" data-bucket="active"><span class="stat-label">维保中</span><strong>${active}</strong><span class="stat-hint">当前在保设备</span></button>
    <button class="stat soon30 ${bucket==='soon30'?'on':''}" data-bucket="soon30"><span class="stat-label">30天内到期</span><strong>${soon}</strong><span class="stat-hint">30 天内需要续保</span></button>
    <button class="stat expired ${bucket==='expired'?'on':''}" data-bucket="expired"><span class="stat-label">已过期</span><strong>${expired}</strong><span class="stat-hint">已超过维保到期日</span></button>
  </div>
  <section class="panel filter-panel"><div class="toolbar">
    <label class="field grow">搜索<input id="q" value="${esc(st.q||'')}" placeholder="项目、客户、联系人、厂商、型号、SN、负责人或合同号"></label>
    <label class="field">项目<select id="projectFilter">${projectOptions}</select></label>
    <label class="field">状态<select id="status"><option value="">全部状态</option><option value="active" ${st.status==='active'?'selected':''}>维保中</option><option value="renewed" ${st.status==='renewed'?'selected':''}>已续保</option><option value="retired" ${st.status==='retired'?'selected':''}>已下架</option></select></label>
    <label class="field">厂商<input id="vendor" list="vendorFilterOptions" value="${esc(st.vendor||'')}" placeholder="选择或输入厂商" autocomplete="off"></label>
    <label class="field">到期从<input id="from" type="date" value="${esc(st.from||'')}"></label>
    <label class="field">到期至<input id="to" type="date" value="${esc(st.to||'')}"></label>
    <div class="field-actions"><button id="find">筛选</button><button class="secondary" id="clearFilter">重置</button></div>
  </div></section>
  <datalist id="vendorFilterOptions">${vendors.map(v=>`<option value="${esc(v)}"></option>`).join('')}</datalist>
  <div class="toolbar device-actions">
    <span class="muted">共 ${ds.length} 台设备${totalAmount?`，维保金额合计 ${money(totalAmount)}`:''}</span>
    <button class="secondary" id="toggleAllProjects" type="button"${ds.some(d=>Number(d.project_id)>0)?'':' disabled'}>展开全部项目信息</button>
    <span class="toolbar-spacer"></span>
    ${state.user.role==='admin'?'<button id="add">＋ 新增设备</button><button class="secondary" id="template">下载导入模板</button><button class="secondary" id="import">批量导入 Excel</button>':''}
  </div>
  <div id="rows">${deviceTable(ds)}</div>`);
  const readFilters=()=>({q:document.querySelector('#q').value.trim(),status:document.querySelector('#status').value,project_id:document.querySelector('#projectFilter').value,vendor:document.querySelector('#vendor').value.trim(),from:document.querySelector('#from').value,to:document.querySelector('#to').value,bucket:st.bucket||''});
  document.querySelector('#find').onclick=()=>{state.deviceQuery=readFilters();render()};
  document.querySelector('#clearFilter').onclick=()=>{state.deviceQuery={};render()};
  document.querySelectorAll('[data-bucket]').forEach(b=>b.onclick=()=>{state.deviceQuery={...readFilters(),bucket:b.dataset.bucket===st.bucket?'':b.dataset.bucket};render()});
  const syncAllProjectBtn=()=>{
    const btn=document.querySelector('#toggleAllProjects');
    const rows=[...document.querySelectorAll('.project-detail-row')];
    if(!btn)return;
    const anyOpen=rows.some(r=>!r.hidden);
    btn.textContent=anyOpen?'收起全部项目信息':'展开全部项目信息';
    btn.disabled=!rows.length;
  };
  const setProjectRow=(id,open)=>{
    const row=document.querySelector(`.project-detail-row[data-project-for="${id}"]`);
    const btn=document.querySelector(`.toggle-project-info[data-id="${id}"]`);
    if(row)row.hidden=!open;
    if(btn){btn.setAttribute('aria-expanded',String(open));btn.textContent=open?'收起信息 ▴':'项目信息 ▾'}
  };
  document.querySelectorAll('.toggle-project-info').forEach(b=>b.onclick=()=>{
    const row=document.querySelector(`.project-detail-row[data-project-for="${b.dataset.id}"]`);
    if(!row)return;
    setProjectRow(b.dataset.id,row.hidden);
    syncAllProjectBtn();
  });
  document.querySelector('#toggleAllProjects')?.addEventListener('click',()=>{
    const rows=[...document.querySelectorAll('.project-detail-row')];
    const open=!rows.some(r=>!r.hidden);
    rows.forEach(r=>setProjectRow(r.dataset.projectFor,open));
    syncAllProjectBtn();
  });
  syncAllProjectBtn();
  document.querySelector('#add')?.addEventListener('click',()=>deviceModal());
  document.querySelector('#template')?.addEventListener('click',()=>download('/devices/template.xlsx'));
  document.querySelector('#import')?.addEventListener('click',()=>uploadFile('/devices/import'));
  document.querySelectorAll('.edit').forEach(b=>b.onclick=()=>deviceModal(ds.find(d=>d.id==b.dataset.id)));
  document.querySelectorAll('.del').forEach(b=>b.onclick=async()=>{if(await confirmDialog({title:'删除设备',message:'确定删除此设备？删除后设备资料和维保金额记录将一并移除。',confirmText:'删除',danger:true})){try{await api('/devices/'+b.dataset.id,{method:'DELETE'});toast('设备已删除','success');render()}catch(e){toast(e.message,'error')}}});
  document.querySelectorAll('.testpush').forEach(b=>b.onclick=()=>deviceTestModal(b.dataset.id));
}

async function deviceModal(d={}){
  const [psRes,strategiesRes,optRes]=await Promise.all([api('/projects'),api('/strategies'),api('/device-options').catch(()=>({data:{vendors:[]}}))]);
  const projects=psRes.data||[];
  const strategies=strategiesRes.data||[];
  const vendors=(optRes.data&&optRes.data.vendors)||[];
  const costRows=Array.isArray(d.maintenance_costs)&&d.maintenance_costs.length?d.maintenance_costs.map(c=>({amount:String(c.amount??''),note:c.note||''})):[];
  const strategyOptions=[[0,'使用全部已启用策略'],...strategies.map(s=>[s.id,`${s.name}（仅此策略）`])].map(([v,l])=>`<option value="${v}" ${Number(d.strategy_override||0)===Number(v)?'selected':''}>${esc(l)}</option>`).join('');
  const statusOptions=[['active','维保中'],['renewed','已续保'],['retired','已下架']].map(([v,l])=>`<option value="${v}" ${(d.status||'active')===v?'selected':''}>${l}</option>`).join('');
  const isEdit=!!d.id;
  const initialProject=Number(d.project_id)>0?projects.find(p=>Number(p.id)===Number(d.project_id)):null;
  let mode=isEdit&&initialProject?'existing':'none';
  const modeOptions=[
    ['none','不关联项目（单采）','设备单独采购，不关联项目，也不需要填写项目信息。'],
    ['existing','选择已有项目','复用已有项目的完整资料；展开项目信息后可查看或修改所选项目资料。'],
    ['new','新增项目信息','填写新项目名称后建立项目，项目其他资料可展开填写，也可留空。'],
  ];
  const wrap=document.createElement('div');wrap.className='modal-backdrop';
  wrap.innerHTML=`<section class="modal modal-wide device-modal">
    <h2>${isEdit?'编辑设备':'新增设备'}</h2>
    <form class="form-grid device-form" id="deviceForm">
      <section class="span-2 form-section project-section">
        <div class="section-head">
          <div><h3>① 项目信息</h3><p class="muted">新增设备默认不关联项目，不需要填写项目信息；可选择已有项目复用完整资料，或新增项目信息。</p></div>
          <span class="section-tag">项目资料</span>
        </div>
        <div class="project-modes" role="radiogroup" aria-label="项目关联方式">
          ${modeOptions.map(([v,title,desc])=>`<label class="mode-option ${v==='existing'&&!projects.length?'disabled':''}"><input type="radio" name="project_mode" value="${v}" ${mode===v?'checked':''} ${v==='existing'&&!projects.length?'disabled':''}><span><b>${title}</b><em>${desc}</em></span></label>`).join('')}
        </div>
        <div id="projectNoneBox" class="project-box project-none" hidden>
          <p class="muted">当前设备将作为<strong>单采设备</strong>保存，不关联任何项目，也不需要填写项目信息。</p>
        </div>
        <div id="projectExistingBox" class="project-box" hidden>
          <label class="project-pick">选择已有项目<select name="existing_project"><option value="">请选择已有项目</option>${projects.map(p=>`<option value="${p.id}" ${initialProject&&Number(p.id)===Number(initialProject.id)?'selected':''}>${esc(p.name)}</option>`).join('')}</select></label>
          <div class="project-info-bar">
            <span class="muted">项目资料默认收起，需要查看或修改时再展开。</span>
            <button type="button" class="secondary" id="toggleExistingProjectInfo" aria-expanded="false" aria-controls="existingProjectInfoWrap">展开项目信息</button>
          </div>
          <div id="existingProjectInfoWrap" hidden>
            <div id="projectSummary" class="project-summary"></div>
            <div class="project-edit-bar">
              <span class="muted" id="projectEditHint">当前直接复用该项目的完整资料，保存设备不会改动项目资料。</span>
              <button type="button" class="secondary" id="toggleProjectEdit">编辑项目信息</button>
            </div>
            <div id="projectEditFields" class="project-fields" hidden>${projectFieldGrid('ep_',initialProject||{})}</div>
          </div>
        </div>
        <div id="projectNewBox" class="project-box" hidden>
          <div class="new-project-name"><label>项目名称（必填）<input name="new_project_name" maxlength="200" placeholder="例如：市第一医院机房维保项目"></label></div>
          <div class="project-info-bar">
            <span class="muted">项目详细资料可留空，需要时展开填写。</span>
            <button type="button" class="secondary" id="toggleNewProjectInfo" aria-expanded="false" aria-controls="newProjectInfoFields">展开项目信息</button>
          </div>
          <div id="newProjectInfoFields" class="project-fields" hidden>${projectFieldGrid('np_')}</div>
        </div>
      </section>

      <section class="span-2 form-section device-section">
        <div class="section-head">
          <div><h3>② 设备信息</h3><p class="muted">填写设备本身的品牌、型号、SN、维保日期和状态等信息；负责人和合同号统一在 ① 项目信息的“我方项目与合同”中维护。</p></div>
          <span class="section-tag">设备资料</span>
        </div>
        <div class="section-grid">
          <label>厂商<input name="vendor" list="vendorOptions" value="${esc(d.vendor||'')}" placeholder="下拉选择或直接输入厂商" autocomplete="off" required></label>
          <label>型号<input name="model" value="${esc(d.model||'')}" required></label>
          <label>SN<input name="serial_number" value="${esc(d.serial_number||'')}" required></label>
          <label>状态<select name="status">${statusOptions}</select></label>
          <label>维保开始<input name="maintenance_start" type="date" value="${esc(d.maintenance_start||'')}" required></label>
          <label>维保结束<input name="maintenance_end" type="date" value="${esc(d.maintenance_end||'')}" required></label>
          <label class="span-2">设备策略覆盖<select name="strategy_override">${strategyOptions}</select></label>
          <label class="span-2">备注<textarea name="notes" rows="2">${esc(d.notes||'')}</textarea></label>
        </div>
        <datalist id="vendorOptions">${vendors.map(v=>`<option value="${esc(v)}"></option>`).join('')}</datalist>
        <datalist id="partnerTypeOptions">${PARTNER_TYPES.map(v=>`<option value="${esc(v)}"></option>`).join('')}</datalist>
      </section>

      <section class="span-2 form-section cost-section">
        <div class="section-head">
          <div><h3>③ 维保金额</h3><p class="muted">按第 1 次、第 2 次……的顺序填写每次维保金额（元），可随时增加或删除次数。</p></div>
          <button type="button" class="secondary" id="addCost">＋ 增加一次维保</button>
        </div>
        <div id="costRows" class="cost-rows"></div>
        <div class="cost-total">维保金额合计：<strong id="costTotal">¥0.00</strong></div>
      </section>

      <div class="span-2 error" hidden></div>
      <div class="span-2 actions"><button type="button" class="secondary cancel">取消</button><button type="submit">保存设备</button></div>
    </form>
  </section>`;
  document.body.append(wrap);
  const form=wrap.querySelector('#deviceForm');
  const modeInputs=[...form.querySelectorAll('input[name="project_mode"]')];
  const existingSelect=form.elements['existing_project'];
  const toggleEditBtn=wrap.querySelector('#toggleProjectEdit');
  const existingInfoToggle=wrap.querySelector('#toggleExistingProjectInfo');
  const existingInfoWrap=wrap.querySelector('#existingProjectInfoWrap');
  const newInfoToggle=wrap.querySelector('#toggleNewProjectInfo');
  const newInfoFields=wrap.querySelector('#newProjectInfoFields');
  let editingExisting=false;
  const setExistingInfoOpen=open=>{
    if(!existingInfoToggle||!existingInfoWrap)return;
    existingInfoWrap.hidden=!open;
    existingInfoToggle.setAttribute('aria-expanded',String(open));
    existingInfoToggle.textContent=open?'隐藏项目信息':'展开项目信息';
  };
  const setNewInfoOpen=open=>{
    if(!newInfoToggle||!newInfoFields)return;
    newInfoFields.hidden=!open;
    newInfoToggle.setAttribute('aria-expanded',String(open));
    newInfoToggle.textContent=open?'隐藏项目信息':'展开项目信息';
  };
  existingInfoToggle.onclick=()=>setExistingInfoOpen(existingInfoWrap.hidden);
  newInfoToggle.onclick=()=>setNewInfoOpen(newInfoFields.hidden);
  const selectedProject=()=>projects.find(p=>String(p.id)===String(existingSelect.value));
  const populateExisting=()=>{
    const p=selectedProject();
    wrap.querySelector('#projectSummary').innerHTML=projectSummary(p);
    const grid=wrap.querySelector('#projectEditFields');
    grid.innerHTML=projectFieldGrid('ep_',p||{});
    grid.hidden=!editingExisting||!p;
    toggleEditBtn.disabled=!p;
    toggleEditBtn.textContent=editingExisting?'收起编辑':'编辑项目信息';
    wrap.querySelector('#projectEditHint').textContent=editingExisting?'修改后的项目资料会在保存设备时一并更新到该项目。':'当前直接复用该项目的完整资料，保存设备不会改动项目资料。';
  };
  const updateProjectMode=()=>{
    const chosen=form.querySelector('input[name="project_mode"]:checked');
    mode=chosen?chosen.value:'none';
    wrap.querySelector('#projectNoneBox').hidden=mode!=='none';
    wrap.querySelector('#projectExistingBox').hidden=mode!=='existing';
    wrap.querySelector('#projectNewBox').hidden=mode!=='new';
    if(mode==='existing'){
      if(!existingSelect.value&&projects.length)existingSelect.value=String((initialProject||projects[0]).id);
      populateExisting();
    }
  };
  modeInputs.forEach(r=>r.onchange=()=>{
    if(!r.checked)return;
    const prev=mode;
    mode=r.value;
    if(mode==='existing'&&prev!=='existing'){editingExisting=false;setExistingInfoOpen(false)}
    if(mode==='new'&&prev!=='new')setNewInfoOpen(false);
    updateProjectMode();
  });
  existingSelect.onchange=()=>{editingExisting=false;populateExisting()};
  toggleEditBtn.onclick=()=>{if(!selectedProject())return;editingExisting=!editingExisting;populateExisting()};
  updateProjectMode();

  const drawCosts=()=>{
    const box=wrap.querySelector('#costRows');
    if(!costRows.length){box.innerHTML='<div class="empty cost-empty">暂无维保金额，点击“增加一次维保”添加</div>'}
    else{box.innerHTML=costRows.map((r,i)=>`<div class="cost-row" data-index="${i}"><span class="cost-seq">第 ${i+1} 次维保</span><label class="cost-amount">金额（元）<input type="number" min="0" step="0.01" inputmode="decimal" placeholder="例如 1200" value="${esc(r.amount)}"></label><button type="button" class="secondary cost-remove" data-index="${i}">删除</button></div>`).join('')}
    box.querySelectorAll('.cost-row').forEach(row=>{
      const i=Number(row.dataset.index);
      row.querySelector('input').oninput=e=>{costRows[i].amount=e.target.value;updateTotal()};
      row.querySelector('.cost-remove').onclick=()=>{costRows.splice(i,1);drawCosts()};
    });
    updateTotal();
  };
  const updateTotal=()=>{let sum=0;for(const r of costRows){const n=Number(r.amount);if(Number.isFinite(n)&&n>0)sum+=n}const el=wrap.querySelector('#costTotal');if(el)el.textContent=money(sum)};
  wrap.querySelector('#addCost').onclick=()=>{costRows.push({amount:'',note:''});drawCosts()};
  wrap.querySelector('.cancel').onclick=()=>wrap.remove();
  drawCosts();
  form.onsubmit=async e=>{
    e.preventDefault();const box=form.querySelector('.error');box.hidden=true;
    const fail=msg=>{box.textContent=msg;box.hidden=false;box.scrollIntoView({block:'nearest'})};
    const costs=[];
    for(let i=0;i<costRows.length;i++){
      const raw=String(costRows[i].amount??'').trim();
      if(raw===''){fail(`请填写第 ${i+1} 次维保金额，或删除该行`);return}
      const amount=Number(raw);
      if(!Number.isFinite(amount)||amount<0){fail(`第 ${i+1} 次维保金额无效`);return}
      costs.push({amount,note:costRows[i].note||''});
    }
    const f=new FormData(form);
    const payload={vendor:f.get('vendor'),model:f.get('model'),serial_number:f.get('serial_number'),maintenance_start:f.get('maintenance_start'),maintenance_end:f.get('maintenance_end'),status:f.get('status'),strategy_override:Number(f.get('strategy_override')||0),notes:f.get('notes'),maintenance_costs:costs};
    const chosenMode=form.querySelector('input[name="project_mode"]:checked')?.value||'none';
    if(chosenMode==='existing'){
      const pid=Number(existingSelect.value||0);
      if(!pid){fail('请选择已有项目，或将项目关联方式改为“不关联项目（单采）”');return}
      payload.project_id=pid;payload.project_name='';
      if(editingExisting)payload.project_info=collectProjectFields(form,'ep_');
    }else if(chosenMode==='new'){
      const newName=String(form.elements['new_project_name'].value||'').trim();
      if(!newName){fail('请填写新项目名称');return}
      if(projects.some(p=>String(p.name||'').trim()===newName)){fail('项目名称已存在，请改用“选择已有项目”复用，或在已有项目中编辑项目信息');return}
      payload.project_id=0;payload.project_name=newName;payload.project_info=collectProjectFields(form,'np_');
    }else{
      payload.project_id=0;payload.project_name='';
    }
    try{await action('/devices'+(d.id?'/'+d.id:''),d.id?'PUT':'POST',payload);wrap.remove();render()}catch(err){fail(err.message)}
  };
}

// formatLabel names a message format, for the interface.
function formatLabel(f){
  return {html:'HTML',txt:'纯文本',markdown:'Markdown'}[f]||'HTML';
}
// The strategy list. Every strategy is a card: the name and the buttons sit
// on one line at the top, the settings are a table of pairs and the message
// is shown below as it will arrive.
async function settings(){const [us,st,tk,opt,bi]=await Promise.all([api('/users'),api('/settings'),api('/push-tokens'),api('/push-options'),api('/backup/info').catch(()=>({data:null}))]);const d=st.data;const chan=d['push.channel']||'wechat';const tmpl=d['push.template']||'markdown';shell(`<h1>系统设置</h1><section class="panel"><h2>推送默认设置</h2><form id="settingsForm" class="toolbar"><label class="span-2">全局 PushPlus Token<input name="pushplus_token" type="password" autocomplete="new-password" placeholder="${d.pushplus_token_configured?'已配置，留空保持不变':'填写全局令牌'}"></label><label>默认发送渠道<select name="push.channel">${opt.data.channels.map(c=>`<option value="${c.value}" ${c.value===chan?'selected':''}>${esc(c.label)}${c.free?'':'（收费）'}</option>`).join('')}</select></label><label>默认消息模板<select name="push.template">${opt.data.templates.map(t=>`<option value="${t}" ${t===tmpl?'selected':''}>${t}</option>`).join('')}</select></label><label>渠道配置参数 option<input name="push.option" value="${esc(d['push.option']||'')}" placeholder="如 webhook / QQ 机器人编码"></label><label>回调地址 callbackUrl<input name="push.callback_url" value="${esc(d['push.callback_url']||'')}" placeholder="可选，异步回调发送结果"></label><label>请求超时（秒）<input name="push.timeout_seconds" type="number" min="1" max="120" value="${esc(d['push.timeout_seconds']||'15')}"></label><label>失败重试次数<input name="push.retry_limit" type="number" min="1" max="20" value="${esc(d['push.retry_limit']||'6')}"></label><label>时区<input name="timezone" value="${esc(d.timezone)}"></label><button>保存设置</button></form><p class="muted">短信（sms）和语音（voice）渠道收费：短信 1 条扣 10 积分，语音 1 条呼叫扣 30 积分。</p></section><section class="panel" style="margin-top:14px"><h2>令牌管理</h2><div class="toolbar"><button id="addToken">＋ 新增令牌</button><span class="muted">已配置 ${d.tokens_total||0} 个，启用 ${d.tokens_enabled||0} 个</span></div><div id="tokenRows">${tokenTable(tk.data)}</div></section><section class="panel" style="margin-top:14px"><h2>账号管理</h2><div class="toolbar"><button id="addUser">＋ 新增账号</button></div>${table(['账号','角色','状态','绑定令牌','首次改密','创建时间','操作'],us.data.map(u=>[esc(u.username),u.role,u.active?'启用':'停用',esc(u.push_token_name||'未绑定'),u.must_change_password?'是':'否',u.created_at,`<button class="secondary userEdit" data-id="${u.id}">管理</button>`]))}</section>${dataPanel(bi.data)}`);document.querySelector('#settingsForm').onsubmit=async e=>{e.preventDefault();const x=Object.fromEntries(new FormData(e.currentTarget));x['push.timeout_seconds']=Number(x['push.timeout_seconds']||15);x['push.retry_limit']=Number(x['push.retry_limit']||6);try{await action('/settings','PUT',x);toast('设置已保存','success');render()}catch(err){toast(err.message,'error')}};document.querySelector('#addToken').onclick=()=>tokenModal(opt.data);document.querySelectorAll('.tokenEdit').forEach(b=>b.onclick=()=>tokenModal(opt.data,tk.data.find(x=>x.id==b.dataset.id)));document.querySelectorAll('.tokenTest').forEach(b=>b.onclick=()=>tokenTestModal(b.dataset.id));document.querySelectorAll('.tokenToggle').forEach(b=>b.onclick=async()=>{try{await action('/push-tokens/'+b.dataset.id+'/enabled','POST',{enabled:b.dataset.enabled==='1'?false:true});toast(b.dataset.enabled==='1'?'令牌已停用':'令牌已启用','success');render()}catch(e){toast(e.message,'error')}});document.querySelectorAll('.tokenDel').forEach(b=>b.onclick=async()=>{const ok=await confirmDialog({title:'删除令牌',message:'确定删除该令牌？被引用的令牌无法删除。',confirmText:'删除令牌',danger:true});if(!ok)return;try{await api('/push-tokens/'+b.dataset.id,{method:'DELETE'});toast('令牌已删除','success');render()}catch(e){toast(e.message,'error')}});document.querySelector('#addUser').onclick=()=>userModal(tk.data);document.querySelectorAll('.userEdit').forEach(b=>b.onclick=()=>userModal(tk.data,us.data.find(x=>x.id==b.dataset.id)));wireDataPanel(()=>settings())}
function tokenTable(tokens){return table(['名称','类型','令牌值','群组编码','渠道','模板','状态','到期时间','备注','操作'],tokens.map(t=>[esc(t.name),t.kind==='user'?'用户令牌':t.kind==='message'?'消息令牌':'群组令牌',esc(t.token_masked||''),esc(t.topic_code||''),esc(t.channel),esc(t.template),`<span class="badge ${t.enabled?'':'warn'}">${t.enabled?'启用':'停用'}</span>`,esc(t.expires_at||''),esc(t.note||''),`<span class="row-actions"><button class="secondary tokenTest" data-id="${t.id}">测试</button><button class="secondary tokenEdit" data-id="${t.id}">编辑</button><button class="secondary tokenToggle" data-id="${t.id}" data-enabled="${t.enabled?'1':'0'}">${t.enabled?'停用':'启用'}</button><button class="danger tokenDel" data-id="${t.id}">删除</button></span>`]))}
async function tokenModal(opt,t={}){const kinds=[['user','用户令牌'],['message','消息令牌'],['group','群组令牌']];modal(t.id?'编辑令牌':'新增令牌',[{name:'name',label:'令牌名称',required:true},{name:'kind',label:'令牌类型',type:'select',options:kinds},{name:'token',label:t.id?'令牌值（留空保持不变）':'令牌值',type:'password',required:!t.id},{name:'topic_code',label:'群组编码（群组令牌必填）'},{name:'channel',label:'发送渠道',type:'select',options:opt.channels.map(c=>[c.value,c.label+(c.free?'':'（收费）')])},{name:'template',label:'消息模板',type:'select',options:opt.templates.map(x=>[x,x])},{name:'option',label:'渠道配置参数 option'},{name:'callback_url',label:'回调地址 callbackUrl'},{name:'expires_at',label:'到期时间',type:'date'},{name:'note',label:'备注'},{name:'enabled',label:'状态',type:'select',options:[[true,'启用'],[false,'停用']]}],{...t,enabled:String(t.enabled??true),channel:t.channel||'wechat',template:t.template||'markdown',kind:t.kind||'user'},v=>{v.enabled=String(v.enabled)==='true';return action('/push-tokens'+(t.id?'/'+t.id:''),t.id?'PUT':'POST',v)})}
async function userModal(tokens=[],u={}){const opts=[['','未绑定（使用策略或默认令牌）'],...tokens.map(t=>[t.id,t.name+(t.enabled?'':'（已停用）')])];modal(u.id?'管理账号':'新增账号',[{name:'username',label:'账号',required:!u.id},{name:'role',label:'角色',type:'select',options:[['admin','管理员'],['viewer','只读老板']]},{name:'password',label:u.id?'重置密码（留空不改）':'初始密码（至少12位）',type:'password',required:!u.id},{name:'push_token_id',label:'绑定推送令牌',type:'select',options:opts},{name:'active',label:'账号状态',type:'select',options:[[true,'启用'],[false,'停用']]}],{...u,active:String(u.active??true),push_token_id:String(u.push_token_id??'')},v=>{v.active=String(v.active)==='true';v.push_token_id=v.push_token_id?Number(v.push_token_id):0;const id=u.id;return action('/users'+(id?'/'+id:''),id?'PUT':'POST',v)})}
function uploadFile(url){const input=document.createElement('input');input.type='file';input.accept='.xlsx';input.onchange=async()=>{const f=input.files[0];if(!f)return;const fd=new FormData();fd.append('file',f);try{const res=await fetch('/api'+url,{method:'POST',headers:{'X-CSRF-Token':state.csrf},body:fd});const x=await res.json();if(!res.ok)throw Error(x.error?.message||'导入失败');const errors=(x.data.errors||[]).map(e=>`第 ${e.row} 行：${e.message}`).join('\n');const warnings=(x.data.warnings||[]).map(e=>`第 ${e.row} 行：${e.message}`).join('\n');toast(`导入完成：成功 ${x.data.imported} 条${warnings?'；项目资料提示：'+warnings.replace(/\n/g,'；'):''}${errors?'；失败明细：'+errors.replace(/\n/g,'；'):''}`,'success',{duration:9000});render()}catch(e){toast(e.message,'error')}};input.click()}
// download saves a file the server produced. It reads the response itself
// instead of going through api(): api() turns a json answer into an object,
// and a download needs the bytes. The backup file is json, so this is the
// difference between saving the file and failing on createObjectURL.
async function download(path,name){
  try{
    const res=await fetch('/api'+path,{credentials:'same-origin'});
    if(!res.ok){
      let message='下载失败：'+res.status;
      if((res.headers.get('content-type')||'').includes('json')){
        try{const x=await res.json();message=x.error?.message||message}catch{}
      }
      throw Error(message);
    }
    const blob=await res.blob();
    // The server knows the file by its date, so its name wins over the
    // last part of the path.
    const disposition=res.headers.get('Content-Disposition')||'';
    const utfName=/filename\*=UTF-8''([^;]+)/i.exec(disposition);
    const plainName=/filename="?([^";]+)"?/i.exec(disposition);
    let suggested='';
    try{suggested=utfName?decodeURIComponent(utfName[1]):(plainName?plainName[1]:'')}catch{}
    const url=URL.createObjectURL(blob);
    const a=document.createElement('a');
    a.href=url;
    a.download=name||suggested||path.split('/').pop();
    document.body.append(a);
    a.click();
    a.remove();
    setTimeout(()=>URL.revokeObjectURL(url),1000);
  }catch(e){toast(e.message,'error')}
}
async function render(){if(!state.user){login();return}if(state.user.must_change_password){shell(`<h1>首次登录请修改密码</h1><form id="pw" class="form" style="max-width:420px"><label>当前密码<input name="current_password" type="password" required></label><label>新密码（至少12位）<input name="new_password" type="password" minlength="12" required></label><button>更新密码</button></form>`);document.querySelector('#pw').onsubmit=async e=>{e.preventDefault();try{await action('/password','POST',Object.fromEntries(new FormData(e.currentTarget)));state.user.must_change_password=false;toast('密码已更新','success');render()}catch(e){toast(e.message,'error')}};return}try{switch(state.page){case'devices':return await devices();case'strategies':return await strategies();case'logs':return await logs();case'settings':return await settings();default:return await dashboard()}}catch{}}
(async()=>{try{const r=await fetch('/api/me');if(r.ok){const x=await r.json();state.user=x.data;state.csrf=x.data.csrf_token}}catch{}render()})();
