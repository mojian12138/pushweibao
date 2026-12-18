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
  const headers=['项目 / 客户','厂商','型号','SN','维保开始','维保到期','剩余天数','维保次数','维保金额合计','负责人','续保跟进','状态',...(admin?['操作']:[])];
  const colCount=headers.length;
  if(!ds.length)return '<div class="empty">没有符合条件的设备</div>';
  const body=ds.map(d=>{
    const costs=Array.isArray(d.maintenance_costs)?d.maintenance_costs:[];
    const hasProject=Number(d.project_id)>0;
    const toggle=hasProject?`<button type="button" class="link-btn toggle-project-info" data-id="${d.id}" aria-expanded="false">项目信息 ▾</button>`:'';
    const f=d.followup;
    const followup=`${f?followupBadge(f):followupBadge(null)}${f&&f.owner?`<div class="muted small">${esc(f.owner)}</div>`:''}${admin&&f&&Number(f.estimated_amount)>0?`<div class="muted small">${money(f.estimated_amount)}</div>`:''}${f&&f.next_follow_up?`<div class="muted small">下次 ${esc(f.next_follow_up)}</div>`:''}`;
    const actions=admin?`<td data-label="操作"><span class="row-actions"><button class="secondary edit" data-id="${d.id}">编辑</button><button class="secondary followupBtn" data-id="${d.id}">跟进</button><button class="secondary testpush" data-id="${d.id}">测试推送</button><button class="danger del" data-id="${d.id}">删除</button></span></td>`:'';
    const row=`<tr class="device-row" data-device-id="${d.id}">
      <td class="project-cell" data-label="项目 / 客户"><div class="project-cell-inner">${projectLabel(d)}${d.customer?`<div class="muted small">${esc(d.customer)}</div>`:''}${toggle}</div></td>
      <td data-label="厂商">${esc(d.vendor)}</td><td data-label="型号">${esc(d.model)}</td><td data-label="SN">${esc(d.serial_number)}</td>
      <td data-label="维保开始">${esc(d.maintenance_start)}</td><td data-label="维保到期">${esc(d.maintenance_end)}</td><td data-label="剩余天数">${daysTag(d.remaining_days)}</td>
      <td data-label="维保次数">${costs.length} 次</td><td data-label="维保金额合计">${money(d.maintenance_total)}</td><td data-label="负责人">${esc((d.project_info&&d.project_info.owner)||d.owner||'')}</td><td data-label="续保跟进">${followup}</td><td data-label="状态">${status(d.status)}</td>${actions}
    </tr>`;
    const detail=hasProject?`<tr class="project-detail-row" data-project-for="${d.id}" hidden><td colspan="${colCount}">${projectInfoPanel(d)}</td></tr>`:'';
    return row+detail;
  }).join('');
  return `<div class="table-wrap device-table-wrap"><table class="device-table"><thead><tr>${headers.map(h=>`<th>${h}</th>`).join('')}</tr></thead><tbody>${body}</tbody></table></div>`;
}

async function devices(){
  const st=state.deviceQuery||{};
  const page=Math.max(1,Number(st.page)||1);
  const limit=Number(st.limit)||20;
  const params=new URLSearchParams(Object.entries({...st,page,limit,paged:1}).filter(([,v])=>v!==''&&v!==undefined&&v!==null&&v!==false));
  let rs=await pageData('/devices?'+params);if(!rs)return;
  if(Array.isArray(rs))rs={items:rs,total:rs.length,limit,offset:0,page:1,has_more:false,summary:{}};
  const ds=rs.items||[];
  const summary=rs.summary||{};
  const total=Number(rs.total??ds.length);
  const totalPages=Math.max(1,Math.ceil(total/limit));
  const [psRes,optRes]=await Promise.all([api('/projects'),api('/device-options').catch(()=>({data:{vendors:[]}}))]);
  const ps=psRes.data||[];
  const vendors=(optRes.data&&optRes.data.vendors)||[];
  const active=summary.active??ds.filter(d=>d.status==='active').length;
  const soon=summary.due_30_days??ds.filter(d=>d.status==='active'&&Number(d.remaining_days)>=0&&Number(d.remaining_days)<=30).length;
  const expired=summary.overdue??ds.filter(d=>d.status==='active'&&Number(d.remaining_days)<0).length;
  const bucket=st.bucket||'';
  const sort=st.sort||'';
  const pageAmount=ds.reduce((s,d)=>s+(Number(d.maintenance_total)||0),0);
  const projectOptions=[`<option value="">全部项目</option>`,`<option value="none" ${st.project_id==='none'?'selected':''}>单采（无项目）</option>`,...ps.map(p=>`<option value="${p.id}" ${String(st.project_id)===String(p.id)?'selected':''}>${esc(p.name)}</option>`)].join('');
  const sortOptions=[['','到期日（近 → 远）'],['end_desc','到期日（远 → 近）'],['priority','最紧急优先'],['project','项目名称'],['customer','客户名称'],['vendor','厂商'],['owner','负责人'],['status','状态']].map(([v,l])=>`<option value="${v}" ${sort===v?'selected':''}>${l}</option>`).join('');
  shell(`<h1>设备管理</h1>
  <div class="stats device-stats">
    <div class="stat active"><span class="stat-label">当前结果</span><strong>${total}</strong><span class="stat-hint">台设备${pageAmount?` · 本页维保合计 ${money(pageAmount)}`:''}</span></div>
    <button class="stat soon30 ${bucket==='active'?'on':''}" data-bucket="active"><span class="stat-label">维保中</span><strong>${active}</strong><span class="stat-hint">当前在保设备</span></button>
    <button class="stat soon30 ${bucket==='due30'||bucket==='soon30'?'on':''}" data-bucket="due30"><span class="stat-label">30天内到期</span><strong>${soon}</strong><span class="stat-hint">30 天内需要续保</span></button>
    <button class="stat expired ${bucket==='overdue'||bucket==='expired'?'on':''}" data-bucket="overdue"><span class="stat-label">已过期</span><strong>${expired}</strong><span class="stat-hint">已超过维保到期日</span></button>
  </div>
  <section class="panel filter-panel"><div class="toolbar">
    <label class="field grow">搜索<input id="q" value="${esc(st.q||'')}" placeholder="项目、客户、联系人、厂商、型号、SN、负责人或合同号"></label>
    <label class="field">项目<select id="projectFilter">${projectOptions}</select></label>
    <label class="field">状态<select id="status"><option value="">全部状态</option><option value="active" ${st.status==='active'?'selected':''}>维保中</option><option value="renewed" ${st.status==='renewed'?'selected':''}>已续保</option><option value="retired" ${st.status==='retired'?'selected':''}>已下架</option></select></label>
    <label class="field">厂商<input id="vendor" list="vendorFilterOptions" value="${esc(st.vendor||'')}" placeholder="选择或输入厂商" autocomplete="off"></label>
    <label class="field">到期从<input id="from" type="date" value="${esc(st.from||'')}"></label>
    <label class="field">到期至<input id="to" type="date" value="${esc(st.to||'')}"></label>
    <label class="field">排序<select id="sort">${sortOptions}</select></label>
    <div class="field-actions"><button id="find">筛选</button><button class="secondary" id="clearFilter">重置</button></div>
  </div></section>
  <datalist id="vendorFilterOptions">${vendors.map(v=>`<option value="${esc(v)}"></option>`).join('')}</datalist>
  <div class="toolbar device-actions">
    <span class="muted">共 ${total} 台设备 · 第 ${Math.min(page,totalPages)} / ${totalPages} 页</span>
    <label class="field inline-field">每页<select id="pageSize"><option value="20" ${limit===20?'selected':''}>20</option><option value="50" ${limit===50?'selected':''}>50</option><option value="100" ${limit===100?'selected':''}>100</option></select></label>
    <button class="secondary" id="toggleAllProjects" type="button"${ds.some(d=>Number(d.project_id)>0)?'':' disabled'}>展开全部项目信息</button>
    <span class="toolbar-spacer"></span>
    ${state.user.role==='admin'?'<button id="add">＋ 新增设备</button><button class="secondary" id="template">下载导入模板</button><button class="secondary" id="import">批量导入 Excel</button>':''}
  </div>
  <div id="rows">${deviceTable(ds)}</div>
  <div class="pager">
    <button class="secondary" id="prevPage" ${page<=1?'disabled':''}>上一页</button>
    <span class="muted">第 ${Math.min(page,totalPages)} / ${totalPages} 页 · 共 ${total} 台</span>
    <button class="secondary" id="nextPage" ${page>=totalPages?'disabled':''}>下一页</button>
  </div>`);
  const readFilters=()=>({q:document.querySelector('#q').value.trim(),status:document.querySelector('#status').value,project_id:document.querySelector('#projectFilter').value,vendor:document.querySelector('#vendor').value.trim(),from:document.querySelector('#from').value,to:document.querySelector('#to').value,bucket:st.bucket||'',sort:document.querySelector('#sort').value,limit:Number(document.querySelector('#pageSize').value)||20,page:1});
  document.querySelector('#find').onclick=()=>{state.deviceQuery=readFilters();render()};
  document.querySelector('#q')?.addEventListener('keydown',e=>{if(e.key==='Enter'){state.deviceQuery=readFilters();render()}});
  document.querySelector('#clearFilter').onclick=()=>{state.deviceQuery={};render()};
  document.querySelector('#sort').onchange=()=>{state.deviceQuery={...readFilters(),sort:document.querySelector('#sort').value};render()};
  document.querySelector('#pageSize').onchange=()=>{state.deviceQuery={...readFilters(),limit:Number(document.querySelector('#pageSize').value)||20};render()};
  document.querySelectorAll('[data-bucket]').forEach(b=>b.onclick=()=>{const dest=b.dataset.bucket;state.deviceQuery={...readFilters(),bucket:(dest==='active'?bucket==='active':bucket===dest)?'':dest,page:1};render()});
  document.querySelector('#prevPage').onclick=()=>{state.deviceQuery={...readFilters(),page:Math.max(1,page-1)};render()};
  document.querySelector('#nextPage').onclick=()=>{state.deviceQuery={...readFilters(),page:Math.min(totalPages,page+1)};render()};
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
  document.querySelectorAll('.followupBtn').forEach(b=>b.onclick=()=>{const d=ds.find(x=>String(x.id)===String(b.dataset.id));if(d)openFollowupModal(d)});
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
