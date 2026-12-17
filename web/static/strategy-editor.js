// strategyTestModal opens a test dialog for a strategy. It shows the
// message of that strategy, rendered from the real devices of the window,
// so that the user can check it before it goes out to everyone. The result
// stays in the dialog and names the token/channel that actually received it.
async function strategyTestModal(x){
  const wrap=document.createElement('div');
  wrap.className='modal-backdrop';
  wrap.innerHTML=`<section class="modal modal-wide" aria-labelledby="strategyTestTitle">
    <h2 id="strategyTestTitle">测试推送 — ${esc(x.name)}</h2>
    <div class="editor">
      <section class="editor-main">
        <label>消息标题<input name="title"></label>
        <label>消息内容<textarea name="content" rows="10"></textarea></label>
        <div class="preview-meta muted small" id="strategyTestCoverage" role="status"></div>
        <div class="test-result-area" id="strategyTestResult" role="status" aria-live="polite"></div>
        <div class="span-2 error" role="alert" hidden></div>
      </section>
      <aside class="editor-side">
        <h3>可用占位符</h3>
        <p class="muted">点击即可插入到光标处</p>
        <div class="marker-list" data-target="content"></div>
        <div class="editor-preview">
          <h4>预览</h4>
          <div class="preview-toolbar">
            <button type="button" class="secondary" id="stPreview">用真实数据预览</button>
          </div>
          <div id="previewBox" class="preview-box muted">尚未预览</div>
        </div>
      </aside>
    </div>
    <div class="actions">
      <button type="button" class="secondary cancel">取消</button>
      <button type="button" id="stSend">发送测试推送</button>
    </div>
  </section>`;
  document.body.append(wrap);
  const areas={content:wrap.querySelector('[name=content]'),title:wrap.querySelector('[name=title]')};
  const list=wrap.querySelector('.marker-list');
  list.innerHTML=markerList(x.type,false).map(m=>`<button type="button" class="marker" data-key="${m.key}" title="${esc(m.label)}">${esc(m.label)}<code>{{${m.key}}}</code></button>`).join('');
  bindMarkers(wrap,areas);
  const box=wrap.querySelector('#previewBox');
  const format=x.format||'markdown';
  const coverage=wrap.querySelector('#strategyTestCoverage');
  const resultEl=wrap.querySelector('#strategyTestResult');
  const errEl=wrap.querySelector('.error');
  const sendBtn=wrap.querySelector('#stSend');
  // The preview renders the window the strategy covers: every device
  // inside the horizon of the trigger, grouped and sorted the way the
  // message will lay them out. The offsets and the horizon travel with the
  // request, so the preview shows what this strategy sends.
  const payload=()=>({kind:x.type,mode:'real',title:areas.title.value,content:areas.content.value,item:x.item_template||'',format,
    offsets:x.type==='milestone'?(x.offsets||[]):[],window_days:x.type==='milestone'?Math.max(...(x.offsets||[90])):0,
    horizon_days:x.type==='monthly'?(x.horizon_days||90):0});
  const showCoverage=d=>{
    const n=Number(d?.window_count||0);
    coverage.textContent=d?`覆盖 ${n} 台设备${n===0?'（窗口内暂无设备，以下使用最近设备作为示例）':''}`:'';
  };
  const preview=async(showErr=true)=>{
    try{
      const d=await previewTemplate('/preview/strategy',payload(),box);
      showCoverage(d);
      return d;
    }catch(e){
      coverage.textContent='预览失败';
      if(showErr)toast('预览失败：'+e.message,'error');
      return null;
    }
  };
  wrap.querySelector('#stPreview').onclick=()=>preview(true);
  wrap.querySelector('.cancel').onclick=()=>wrap.remove();
  sendBtn.onclick=async()=>{
    errEl.hidden=true;resultEl.innerHTML='';
    const label=sendBtn.textContent;
    sendBtn.disabled=true;sendBtn.textContent='发送中…';sendBtn.setAttribute('aria-busy','true');
    try{
      const d=await preview(false);
      if(!d)throw Error('消息预览失败，无法测试推送');
      const r=await action('/strategies/'+x.id+'/test','POST',{title:d.title,content:d.content,format});
      const data=r.data||{};
      resultEl.innerHTML=`<div class="test-result ok">测试推送已发送${data.receiver?` · 实际接收：<b>${esc(data.receiver)}</b>（${esc(data.channel||'默认渠道')}）`:''}${data.recipients_text?` · 策略接收账号：${esc(data.recipients_text)}`:''}${data.msg_id?` · 流水号 ${esc(data.msg_id)}`:''}</div>`;
      toast('测试推送已发送'+(data.receiver?`，实际接收：${data.receiver}`:''),'success',{duration:6000});
    }catch(e){
      errEl.textContent=e.message;errEl.hidden=false;
      resultEl.innerHTML=`<div class="test-result fail">测试推送失败：${esc(e.message)}</div>`;
      toast('测试推送失败：'+e.message,'error');
    }finally{sendBtn.disabled=false;sendBtn.textContent=label;sendBtn.removeAttribute('aria-busy')}
  };
  // The strategy's own template is rendered first, so the dialog starts
  // from what the strategy really sends.
  const d=await preview(false);
  if(d){areas.title.value=d.title||'';areas.content.value=d.content||'';}
}

// The strategy editor is a modal with the trigger of the strategy on the
// left and the template editor on the right. The trigger is picked from the
// visual presets of its type, or written as a cron expression.
