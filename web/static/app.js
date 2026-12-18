// Application entry: login/password gate and page routing. The features live
// in core.js, dashboard.js, devices.js and settings.js so each page can be
// changed and reviewed on its own.
async function render(){
  if(!state.user){login();return}
  if(state.user.must_change_password){
    shell(`<h1>首次登录请修改密码</h1><form id="pw" class="form" style="max-width:420px"><label>当前密码<input name="current_password" type="password" required></label><label>新密码（至少12位）<input name="new_password" type="password" minlength="12" required></label><button>更新密码</button></form>`);
    document.querySelector('#pw').onsubmit=async e=>{e.preventDefault();try{const r=await action('/password','POST',Object.fromEntries(new FormData(e.currentTarget)));state.user.must_change_password=false;if(r.data&&r.data.csrf_token)state.csrf=r.data.csrf_token;toast('密码已更新','success');render()}catch(e){toast(e.message,'error')}};
    return;
  }
  try{switch(state.page){case'devices':return await devices();case'strategies':return await strategies();case'logs':return await logs();case'settings':return await settings();default:return await dashboard()}}catch{}
}
(async()=>{try{const r=await fetch('/api/me');if(r.ok){const x=await r.json();state.user=x.data;state.csrf=x.data.csrf_token}}catch{}render()})();
