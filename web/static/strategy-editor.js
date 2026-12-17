// strategyDirectTest sends a test push for a strategy directly from the card.
// The server renders the strategy's live template with the current devices,
// so the message is what the strategy would really send when it fires. The
// push is recorded in notification_outbox and appears in the strategy's
// "查看推送记录" dialog.

async function strategyDirectTest(x,btn){
  if(!x||!btn||btn.disabled)return;
  const label=btn.textContent;
  btn.disabled=true;btn.textContent='发送中…';btn.setAttribute('aria-busy','true');
  try{
    const r=await action('/strategies/'+x.id+'/test','POST',{auto_render:true});
    const d=r.data||{};
    const parts=['测试推送已发送'];
    if(d.receiver)parts.push(`实际接收：${d.receiver}${d.channel?`（${d.channel}）`:''}`);
    if(d.recipients_text)parts.push(`策略接收账号：${d.recipients_text}`);
    if(typeof d.window_count==='number')parts.push(`覆盖 ${d.window_count} 台设备`);
    if(d.recorded)parts.push('已写入推送记录');
    toast(parts.join(' · '),'success',{duration:8000});
    strategies();
  }catch(e){
    toast('测试推送失败：'+e.message,'error',{duration:8000});
    // A failed delivery is recorded too, so refresh the card and records.
    if(e.status===502)strategies();
  }finally{btn.disabled=false;btn.textContent=label;btn.removeAttribute('aria-busy')}
}
