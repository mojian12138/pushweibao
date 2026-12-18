// The settings page: push token management, accounts, operator status and the
// backup panel. Push defaults live on each token, so no global push form is
// shown here.
async function settings(){
  const [us,tk,opt,bi,st]=await Promise.all([api('/users'),api('/push-tokens'),api('/push-options'),api('/backup/info').catch(()=>({data:null})),api('/system/status').catch(()=>({data:null}))]);
  const tokens=tk.data||[];
  const enabled=tokens.filter(t=>t.enabled).length;
  shell(`<h1>系统设置</h1>
  <section class="panel" id="tokens"><h2>令牌管理</h2><div class="toolbar"><button id="addToken">＋ 新增令牌</button><span class="muted">已配置 ${tokens.length} 个，启用 ${enabled} 个</span></div><div id="tokenRows">${tokenTable(tokens)}</div><p class="muted">推送渠道、消息模板、令牌值都在令牌中维护；策略和账号直接选择令牌即可。</p></section>
  <section class="panel" style="margin-top:14px"><h2>账号管理</h2><div class="toolbar"><button id="addUser">＋ 新增账号</button></div>${table(['账号','角色','状态','绑定令牌','首次改密','创建时间','操作'],us.data.map(u=>[esc(u.username),u.role,u.active?'启用':'停用',esc(u.push_token_name||'未绑定'),u.must_change_password?'是':'否',u.created_at,`<button class="secondary userEdit" data-id="${u.id}">管理</button>`]))}</section>
  ${runtimePanel(st.data)}
  ${dataPanel(bi.data)}`);
  document.querySelector('#addToken').onclick=()=>tokenModal(opt.data);
  document.querySelectorAll('.tokenEdit').forEach(b=>b.onclick=()=>tokenModal(opt.data,tokens.find(x=>x.id==b.dataset.id)));
  document.querySelectorAll('.tokenTest').forEach(b=>b.onclick=()=>tokenTestModal(b.dataset.id));
  document.querySelectorAll('.tokenToggle').forEach(b=>b.onclick=async()=>{try{await action('/push-tokens/'+b.dataset.id+'/enabled','POST',{enabled:b.dataset.enabled==='1'?false:true});toast(b.dataset.enabled==='1'?'令牌已停用':'令牌已启用','success');render()}catch(e){toast(e.message,'error')}});
  document.querySelectorAll('.tokenDel').forEach(b=>b.onclick=async()=>{const ok=await confirmDialog({title:'删除令牌',message:'确定删除该令牌？被引用的令牌无法删除。',confirmText:'删除令牌',danger:true});if(!ok)return;try{await api('/push-tokens/'+b.dataset.id,{method:'DELETE'});toast('令牌已删除','success');render()}catch(e){toast(e.message,'error')}});
  document.querySelector('#addUser').onclick=()=>userModal(tokens);
  document.querySelectorAll('.userEdit').forEach(b=>b.onclick=()=>userModal(tokens,us.data.find(x=>x.id==b.dataset.id)));
  document.querySelectorAll('.fix-btn').forEach(b=>b.onclick=()=>{const sec=b.dataset.goSection||'';if(sec){const target=document.getElementById(sec);if(target){target.scrollIntoView({behavior:'smooth',block:'start'});target.classList.add('flash-focus');setTimeout(()=>target.classList.remove('flash-focus'),1800)}}else{goPage(b.dataset.goPage||'logs','')}});
  wireDataPanel(()=>settings());
  applyPendingSection();
}
// runtimePanel shows the health information an administrator needs to see
// whether reminders are actually running: last scan, queue backlog, backup
// age and free disk space.
function runtimePanel(st){
  if(!st)return '';
  const outbox=st.outbox||{};
  const backup=st.backup||{};
  const disk=st.disk||{};
  const backupText=backup.count?`${esc(backup.name||'')}（${Number(backup.age_hours||0).toFixed(1)} 小时前，共 ${backup.count} 份${backup.last_export_at?`，上次下载 ${esc(backup.last_export_at)}`:''}）`:'暂无覆盖恢复副本';
  const rows=[
    ['数据库迁移版本',esc(st.schema_version||'未知')],
    ['最近一次扫描',esc(st.last_scan_at||st.last_scan_date||'尚未扫描')],
    ['最近一次成功推送',esc(st.last_success_at||'暂无记录')],
    ['连续推送失败',`${st.consecutive_failures||0} 次${st.last_failure_error?`；最近错误：${esc(st.last_failure_error)}`:''}`],
    ['待发送队列',`待发送 ${outbox.pending||0}，到期待发送 ${outbox.due||0}，失败 ${outbox.failed||0}，发送中 ${outbox.sending||0}，发送中卡住 ${outbox.stuck_sending||0}，永久失败 ${outbox.permanent_failed||0}`],
    ['最近备份',`${backupText}${backup.overdue?' <span class="badge warn">已逾期，建议重新备份</span>':' <span class="badge">备份及时</span>'}`],
    ['磁盘剩余空间',disk.total_bytes?`${formatBytes(disk.free_bytes)} / ${formatBytes(disk.total_bytes)}`:'未知'],
    ['数据保留',st.retention_days>0?`日志与已发送记录保留 ${st.retention_days} 天`:'不自动清理'],
    ['扫描与补发','扫描间隔 '+esc(st.scheduler?.scan_interval||'')+'，停机补发窗口 '+esc(st.catch_up_window_minutes??0)+' 分钟'],
  ];
  return `${statusLightsPanel(st)}<section class="panel" style="margin-top:14px"><div class="panel-head"><h2>运行状态</h2><span class="muted">数据库、调度队列与本机磁盘</span></div>${table(['项目','状态'],rows.map(r=>[r[0],r[1]]))}</section>`;
}
function tokenTable(tokens){return table(['名称','类型','令牌值','群组编码','渠道','模板','状态','到期时间','备注','操作'],tokens.map(t=>[esc(t.name),t.kind==='user'?'用户令牌':t.kind==='message'?'消息令牌':'群组令牌',esc(t.token_masked||''),esc(t.topic_code||''),esc(t.channel),esc(t.template),`<span class="badge ${t.enabled?'':'warn'}">${t.enabled?'启用':'停用'}</span>`,esc(t.expires_at||''),esc(t.note||''),`<span class="row-actions"><button class="secondary tokenTest" data-id="${t.id}">测试</button><button class="secondary tokenEdit" data-id="${t.id}">编辑</button><button class="secondary tokenToggle" data-id="${t.id}" data-enabled="${t.enabled?'1':'0'}">${t.enabled?'停用':'启用'}</button><button class="danger tokenDel" data-id="${t.id}">删除</button></span>`]))}
async function tokenModal(opt,t={}){const kinds=[['user','用户令牌'],['message','消息令牌'],['group','群组令牌']];modal(t.id?'编辑令牌':'新增令牌',[{name:'name',label:'令牌名称',required:true},{name:'kind',label:'令牌类型',type:'select',options:kinds},{name:'token',label:t.id?'令牌值（留空保持不变）':'令牌值',type:'password',required:!t.id},{name:'topic_code',label:'群组编码（群组令牌必填）'},{name:'channel',label:'发送渠道',type:'select',options:opt.channels.map(c=>[c.value,c.label+(c.free?'':'（收费）')])},{name:'template',label:'消息模板',type:'select',options:opt.templates.map(x=>[x,x])},{name:'option',label:'渠道配置参数 option'},{name:'callback_url',label:'回调地址 callbackUrl'},{name:'expires_at',label:'到期时间',type:'date'},{name:'note',label:'备注'},{name:'enabled',label:'状态',type:'select',options:[[true,'启用'],[false,'停用']]}],{...t,enabled:String(t.enabled??true),channel:t.channel||'wechat',template:t.template||'markdown',kind:t.kind||'user'},v=>{v.enabled=String(v.enabled)==='true';return action('/push-tokens'+(t.id?'/'+t.id:''),t.id?'PUT':'POST',v)})}
async function userModal(tokens=[],u={}){const opts=[['','未绑定（使用策略或默认令牌）'],...tokens.map(t=>[t.id,t.name+(t.enabled?'':'（已停用）')])];modal(u.id?'管理账号':'新增账号',[{name:'username',label:'账号',required:!u.id},{name:'role',label:'角色',type:'select',options:[['admin','管理员'],['viewer','只读老板']]},{name:'password',label:u.id?'重置密码（留空不改）':'初始密码（至少12位）',type:'password',required:!u.id},{name:'push_token_id',label:'绑定推送令牌',type:'select',options:opts},{name:'active',label:'账号状态',type:'select',options:[[true,'启用'],[false,'停用']]}],{...u,active:String(u.active??true),push_token_id:String(u.push_token_id??'')},v=>{v.active=String(v.active)==='true';v.push_token_id=v.push_token_id?Number(v.push_token_id):0;const id=u.id;return action('/users'+(id?'/'+id:''),id?'PUT':'POST',v)})}
