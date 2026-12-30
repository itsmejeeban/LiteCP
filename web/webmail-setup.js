(() => {
  "use strict";
  const cp=window.LiteCP, panel=document.createElement("article");
  panel.className="panel"; panel.id="webmailSetupPanel";
  panel.innerHTML=`<div class="panel-head"><div><h2>First-time webmail setup</h2><p>Connect webmail to this server’s existing mailboxes.</p></div></div><form class="settings-body" id="webmailSetupForm"><div class="two-column-fields"><label class="field"><span>Public mail hostname</span><input name="hostname" placeholder="mail.example.com" autocomplete="off" required></label><label class="field"><span>Webmail HTTPS port</span><input name="port" type="number" min="1024" max="65535" value="8444" required></label></div><p class="feature-note">Point the hostname to this server. TLS certificates and mail connections are configured automatically.</p><p role="status" data-setup-status>Loading configuration…</p><section class="webmail-setup-progress hidden" data-setup-progress><ol aria-label="Webmail configuration stages"><li data-stage="certificate">TLS certificate</li><li data-stage="install">Install &amp; configure</li><li data-stage="verify">Verify services</li></ol><div class="webmail-stage-bar" data-setup-bar aria-hidden="true"></div><details data-setup-details><summary>Configuration log</summary><pre data-setup-log aria-label="Webmail configuration log"></pre></details></section><div class="feature-actions webmail-setup-actions"><button type="submit" class="button button-primary">Configure webmail</button><button type="button" class="button button-secondary" data-setup-refresh>Refresh status</button><a class="button button-secondary hidden" data-setup-open target="_blank" rel="noopener">Open webmail</a></div></form>`;
  document.querySelector('[data-page-view="email"]').append(panel);
  const form=panel.querySelector("form"),status=panel.querySelector('[data-setup-status]'),submit=form.querySelector('[type="submit"]');
  const log=panel.querySelector('[data-setup-log]'),details=panel.querySelector('[data-setup-details]');
  function showLog(lines,running,failed){
    const follow=!details.open||log.scrollHeight-log.clientHeight-log.scrollTop<=4;
    const output=lines.join('\n')||'Waiting for setup output…';
    if(log.textContent!==output)log.textContent=output;
    if(running||failed)details.open=true;
    if(failed||(running&&follow))log.scrollTop=log.scrollHeight;
  }
  function failureMessage(lines){
    if(lines.some(line=>/^Job for postfix\.service failed\b/i.test(line))){
      return 'Postfix failed to start. Check the Postfix service journal on this server before retrying Webmail setup.';
    }
    return 'Configuration failed. Review the last lines of the log, correct the reported issue, then retry.';
  }
  const setupPage=()=>location.hash==='#email/configure-webmail';
  let populated=false,timer,sequence=0;
  function publish(state,result){
    const system=state.system,running=result.status==='running';
    const available=running ? system.webmailAvailable : result.configured;
    const url=available ? result.url || system.webmailUrl : '';
    if(system.webmailAvailable===available && system.webmailUrl===url && !!system.webmailSetupRunning===running)return;
    system.webmailAvailable=available;
    system.webmailUrl=url;
    system.webmailSetupRunning=running;
    window.dispatchEvent(new CustomEvent('litecp:webmail-status',{detail:{configured:available,status:result.status}}));
  }
  async function refresh(){
    clearTimeout(timer);
    const id=++sequence,state=cp.state(),full=setupPage();
    if(!state?.system || state.accessRole)return;
    try{
      const result=await cp.api('/api/mail/webmail-configure'+(full?'':'?statusOnly=1'));
      if(id!==sequence)return;
      // A full panel refresh replaces the state object. Never apply an older
      // setup response to the replacement or to a different session.
      if(state!==cp.state()){
        if(setupPage() || result.status==='running' || (result.configured && !cp.state()?.system?.webmailAvailable))timer=setTimeout(refresh,1000);
        return;
      }
      if(typeof result.configured!=='boolean')throw new Error('Could not determine webmail status.');
      const running=result.status==='running',configured=result.configured;
      publish(state,result);
      if(running)timer=setTimeout(refresh,setupPage()?4000:8000);
      if(!full || !setupPage())return;
      if(!populated){for(const key of ['hostname','port'])form.elements[key].value=key==='hostname'?(result.hostname?.includes('.')?result.hostname:''):(result.port||8444);populated=true;}
      panel.querySelector('h2').textContent=configured?'Webmail configuration':'First-time webmail setup';
      const failed=result.status==='failed'||result.status==='interrupted';
      const stages=['certificate','install','verify'],currentStage=result.stage||'certificate';
      const lines=result.log||[];
      status.textContent=running?'Configuring webmail. You may leave this page; setup continues on the server.':failed?failureMessage(lines):configured?'Webmail is configured.':'Enter your mail hostname and port to start.';
      status.classList.toggle('webmail-setup-error',failed);
      panel.querySelector('[data-setup-progress]').classList.toggle('hidden',!running&&!failed&&!configured);
      panel.querySelector('[data-setup-bar]').classList.toggle('is-running',running);
      panel.querySelectorAll('[data-stage]').forEach((step,index)=>{step.classList.toggle('is-done',configured||currentStage==='complete'||index<stages.indexOf(currentStage));step.classList.toggle('is-current',!configured&&step.dataset.stage===currentStage);step.classList.toggle('is-failed',failed&&step.dataset.stage===currentStage);});
      showLog(lines,running,failed);
      submit.disabled=running||configured;for(const field of form.querySelectorAll('input'))field.disabled=running||configured;
      const open=panel.querySelector('[data-setup-open]');open.classList.toggle('hidden',!configured||!result.url);if(result.url&&/^https:\/\//.test(result.url))open.href=result.url;
    }catch(error){
      if(id!==sequence || state!==cp.state())return;
      if(full && setupPage())status.textContent=error.message;
      if(state.system.webmailSetupRunning && error.status!==401 && error.status!==403)timer=setTimeout(refresh,10000);
    }
  }
  form.onsubmit=async event=>{
    event.preventDefault();if(!form.reportValidity())return;
    if(!await window.LiteCPDialogs.confirm('Configure Roundcube webmail and its local mail connections? Required packages will be installed, the webmail port opened, and mail/PHP/Nginx services restarted. Existing mailboxes are kept.',{title:'Configure webmail',confirmText:'Configure webmail'}))return;
    submit.disabled=true;status.classList.remove('webmail-setup-error');status.textContent='Starting webmail setup…';panel.querySelector('[data-setup-progress]').classList.remove('hidden');panel.querySelector('[data-setup-bar]').classList.add('is-running');
    try{
      const body=Object.fromEntries(new FormData(form));body.port=Number(body.port);
      const state=cp.state();
      await cp.api('/api/mail/webmail-configure',{method:'POST',body});
      if(state===cp.state())publish(state,{status:'running'});
      await refresh();
    }catch(error){status.textContent=error.message;submit.disabled=false;panel.querySelector('[data-setup-bar]').classList.remove('is-running');}
  };
  panel.querySelector('[data-setup-refresh]').onclick=refresh;
  // LiteCP's sidebar uses pushState, which does not fire hashchange.
  function checkMailPage(){
    const state=cp.state();
    if(!state?.system || state.accessRole || cp.demo)return;
    const showsStatus=/^#email(?:\/|$)/.test(location.hash) || location.hash==='#dashboard' || !location.hash;
    if(setupPage() || (!state.system.webmailAvailable && showsStatus))refresh();
  }
  const navigate=window.LiteCPFeatures.navigate;
  window.LiteCPFeatures.navigate=page=>{navigate?.(page);if(page==='email')checkMailPage();};
  document.addEventListener('visibilitychange',()=>{if(!document.hidden)checkMailPage();});
  if(location.hash.startsWith('#email'))checkMailPage();
})();
