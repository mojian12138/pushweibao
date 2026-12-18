// Shared foundations for every page: state, toasts, dialogs, the API
// wrapper, the page frame and the formatters used across the interface.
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
function shell(content){app.innerHTML=`<div class="shell"><aside class="sidebar"><div class="brand">维保提醒</div><nav class="nav">${[['dashboard','看板'],['devices','设备管理'],['strategies','通知策略'],...(state.user.role==='admin'?[['logs','系统日志'],['settings','系统设置']]:[])].map(([id,label])=>`<button data-page="${id}" class="${state.page===id?'active':''}">${label}</button>`).join('')}</nav></aside><section class="content"><header class="topbar"><span>${esc(state.user.username)} · ${state.user.role==='admin'?'管理员':'只读'}</span><button id="logout" class="secondary">退出</button></header><main class="page">${content}</main></section></div>`;app.querySelectorAll('[data-page]').forEach(b=>b.onclick=()=>{state.page=b.dataset.page;state.focusSection='';state.pendingSection='';render()});app.querySelector('#logout').onclick=async()=>{try{await api('/logout',{method:'POST'})}catch{}state.user=null;render()};setTimeout(applyPendingSection,0)}
function goPage(page,section=''){state.page=page;state.focusSection=section;state.pendingSection=section;render()}
function applyPendingSection(){const id=state.focusSection||state.pendingSection;if(!id)return false;const target=document.getElementById(id);if(!target)return false;state.focusSection='';state.pendingSection='';setTimeout(()=>{target.scrollIntoView({behavior:'smooth',block:'start'});target.classList.add('flash-focus');setTimeout(()=>target.classList.remove('flash-focus'),1800)},60);return true}
function login(){app.innerHTML=`<section class="login"><h1>维保提醒系统</h1><form id="loginForm" class="form"><label>账号<input name="username" autocomplete="username" required></label><label>密码<input name="password" type="password" autocomplete="current-password" required></label><div id="loginError" class="error" hidden></div><button>登录</button></form></section>`;app.querySelector('#loginForm').onsubmit=async e=>{e.preventDefault();const f=new FormData(e.currentTarget);try{const r=await fetch('/api/login',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(Object.fromEntries(f))});const x=await r.json();if(!r.ok)throw Error(x.error?.message||'登录失败');state.user=x.data;state.csrf=x.data.csrf_token;render()}catch(err){const n=app.querySelector('#loginError');n.textContent=err.message;n.hidden=false}}}
function modal(title,fields,initial={},submit){const wrap=document.createElement('div');wrap.className='modal-backdrop';wrap.innerHTML=`<section class="modal"><h2>${title}</h2><form class="form-grid">${fields.map(f=>`<label class="${f.wide?'span-2':''}">${f.label}${f.type==='select'?`<select name="${f.name}">${f.options.map(o=>`<option value="${esc(o[0])}">${esc(o[1])}</option>`).join('')}</select>`:f.type==='textarea'?`<textarea name="${f.name}" rows="3"></textarea>`:`<input name="${f.name}" type="${f.type||'text'}" ${f.required?'required':''} ${f.min!==undefined?`min="${f.min}"`:''} ${f.step!==undefined?`step="${f.step}"`:''}>`}</label>`).join('')}<div class="span-2 error" hidden></div><div class="span-2 actions"><button type="button" class="secondary cancel">取消</button><button>保存</button></div></form></section>`;document.body.append(wrap);const form=wrap.querySelector('form');for(const f of fields){const x=form.elements[f.name];if(!x)continue;if(initial[f.name]!==undefined)x.value=initial[f.name]}wrap.querySelector('.cancel').onclick=()=>wrap.remove();form.onsubmit=async e=>{e.preventDefault();const out={};for(const f of fields){let v=form.elements[f.name]?.value;if(f.number)v=Number(v);out[f.name]=v}try{await submit(out);wrap.remove();render()}catch(err){const box=form.querySelector('.error');box.textContent=err.message;box.hidden=false}}}
const action=(path,method,data)=>api(path,{method,body:JSON.stringify(data)});
async function pageData(path){const el=document.querySelector('.page')||app;el.innerHTML='<div class="loading">正在加载…</div>';try{return (await api(path)).data}catch(e){el.innerHTML=`<div class="error">${esc(e.message)} <button class="secondary retry-render">重试</button></div>`;el.querySelector('.retry-render')?.addEventListener('click',()=>render());throw e}}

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
function uploadFile(url){const input=document.createElement('input');input.type='file';input.accept='.xlsx';input.onchange=async()=>{const f=input.files[0];if(!f)return;const fd=new FormData();fd.append('file',f);try{const res=await fetch('/api'+url,{method:'POST',headers:{'X-CSRF-Token':state.csrf},body:fd});const x=await res.json();if(!res.ok)throw Error(x.error?.message||'导入失败');const errors=(x.data.errors||[]).map(e=>`第 ${e.row} 行：${e.message}`).join('\n');const warnings=(x.data.warnings||[]).map(e=>`第 ${e.row} 行：${e.message}`).join('\n');toast(`导入完成：成功 ${x.data.imported} 条${warnings?'；项目资料提示：'+warnings.replace(/\n/g,'；'):''}${errors?'；失败明细：'+errors.replace(/\n/g,'；'):''}`,'success',{duration:9000});render()}catch(e){toast(e.message,'error')}};input.click()}

function table(headers,rows){if(!rows.length)return '<div class="empty">暂无数据</div>';return `<div class="table-wrap"><table><thead><tr>${headers.map(x=>`<th>${x}</th>`).join('')}</tr></thead><tbody>${rows.map(r=>`<tr>${r.map(x=>`<td>${x??''}</td>`).join('')}</tr>`).join('')}</tbody></table></div>`}
function status(s){const labels={active:'维保中',renewed:'已续保',retired:'已下架'};return `<span class="badge ${s==='retired'?'bad':s==='renewed'?'warn':''}">${labels[s]||s}</span>`}
function money(n){n=Number(n)||0;return '¥'+n.toLocaleString('zh-CN',{minimumFractionDigits:2,maximumFractionDigits:2})}
function projectLabel(d){return d.project?esc(d.project):'<span class="badge plain-badge">单采</span>'}
function formatLabel(f){return {html:'HTML',txt:'纯文本',markdown:'Markdown'}[f]||'HTML'}
function formatBytes(n){n=Number(n)||0;if(n<1024)return n+' B';if(n<1024*1024)return (n/1024).toFixed(1)+' KB';return (n/1024/1024).toFixed(1)+' MB'}
function daysTag(n){n=Number(n);const text=n<0?`已过期 ${-n} 天`:n===0?'今天到期':`${n} 天后到期`;return `<span class="badge ${n<0?'bad':n<=30?'warn':n<=90?'info':''}">${text}</span>`}
function daysText(n){n=Number(n);return n<0?`已过期 ${-n} 天`:n===0?'今天到期':`还有 ${n} 天到期`}

const FOLLOWUP_STATUSES=[['not_contacted','未联系'],['contacted','已联系'],['quoting','报价中'],['renewed','已续保'],['abandoned','已放弃']];
const FOLLOWUP_LABELS=Object.fromEntries(FOLLOWUP_STATUSES);
function followupBadge(f){const s=(f&&f.status)||'not_contacted';return `<span class="badge followup-${s}">${FOLLOWUP_LABELS[s]||s}</span>`}
function openFollowupModal(d){
  const f=d.followup||{};
  const initial={status:f.status||'not_contacted',owner:f.owner||(d.project_info&&d.project_info.owner)||d.owner||'',estimated_amount:f.estimated_amount??'',next_follow_up:f.next_follow_up||'',note:f.note||''};
  modal(`记录跟进 · ${d.vendor||''} ${d.model||''}`,[
    {name:'status',label:'跟进状态',type:'select',options:FOLLOWUP_STATUSES},
    {name:'owner',label:'负责人'},
    {name:'estimated_amount',label:'预计续保金额（元）',type:'number',min:0,step:'0.01',number:true},
    {name:'next_follow_up',label:'下次跟进日期',type:'date'},
    {name:'note',label:'跟进备注',type:'textarea',wide:true},
  ],initial,async v=>{if(v.estimated_amount===''||v.estimated_amount===undefined||Number.isNaN(v.estimated_amount))v.estimated_amount=0;const r=await action('/devices/'+d.id+'/followup','PUT',v);toast('续保跟进已保存','success');return r});
}
function copyText(text){
  const value=String(text||'');
  if(navigator.clipboard&&navigator.clipboard.writeText){
    return navigator.clipboard.writeText(value).then(()=>true).catch(()=>legacyCopy(value));
  }
  return Promise.resolve(legacyCopy(value));
}
function legacyCopy(value){
  const ta=document.createElement('textarea');ta.value=value;ta.setAttribute('readonly','');ta.style.position='fixed';ta.style.opacity='0';document.body.append(ta);ta.select();
  let ok=false;try{ok=document.execCommand('copy')}catch{}ta.remove();return ok;
}
function printNode(content,title='打印'){
  let area=document.getElementById('printArea');
  if(!area){area=document.createElement('div');area.id='printArea';area.className='print-area';document.body.append(area)}
  area.innerHTML=`<h1>${esc(title)}</h1>${content}`;
  setTimeout(()=>window.print(),80);
}
