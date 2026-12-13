(() => {
 'use strict';
 const cp=window.LiteCP,esc=cp.escapeHTML,page=document.createElement('section');
 page.className='page';page.dataset.pageView='website-redis';
 page.innerHTML=`<div class="page-heading"><div><h1>Redis</h1><p>Private, separate Redis caches for native PHP websites.</p></div></div><article class="panel"><div class="settings-body"><label class="field"><span>Website</span><select aria-label="Redis website" data-site></select></label><p role="status" data-status>Select a website.</p><p>Cache only: data may be evicted and is lost when Redis restarts. Do not use this instance for sessions or queues. Connect your application explicitly; enabling Redis does not change application configuration.</p></div></article><article class="panel" data-details hidden><div class="panel-head"><h2>Website cache</h2><button class="button button-secondary" data-refresh>Refresh</button></div><form class="settings-body" data-form><p data-install></p><p data-policy role="status"></p><label class="redis-cache-toggle"><input type="checkbox" name="enabled"><span>Enable Redis cache</span></label><label class="field"><span>Cache memory limit (MiB)</span><input type="number" name="memoryMiB" min="16" max="65536" required value="64"></label><p>Redis has an additional 64 MiB process allowance. With Resource Limit enabled, Redis also counts toward the website's total RAM. Disable Redis before changing resource enforcement.</p><label class="field"><span>Private UNIX socket</span><input readonly aria-label="Redis socket" data-socket></label><p>TCP access is disabled. Only this website's runtime user and the administrator can access its socket. Configure your application or WordPress object-cache plugin to use this socket. <span data-hosting-admin-only>Install the Redis PHP extension in Server Environment → PHP Extension if needed.</span><span data-hosting-customer-only>Contact your administrator if the PHP Redis extension is unavailable.</span></p><div class="form-actions"><button class="button button-primary" data-save>Save settings</button><button type="button" class="button button-secondary" data-restart>Restart cache</button></div></form><div class="settings-body"><h3>Live usage</h3><dl data-metrics></dl><p>Metrics refresh every five seconds while this page is visible.</p></div></article>`;
 document.querySelector('.main-content').append(page);
 const nav=document.createElement('a');nav.className='nav-item';nav.dataset.page='website-redis';nav.href='#website-redis';nav.innerHTML='<img src="assets/sidebar/redis.svg" width="20" height="20" alt=""><span>Redis</span>';nav.onclick=e=>{e.preventDefault();cp.navigate('website-redis');};document.querySelector('.nav').append(nav);
 const $=s=>page.querySelector(s),picker=$('[data-site]'),form=$('[data-form]');let busy=false,sequence=0,timer=null,loaded='',current=null,operationError='';
 const visible=()=>!!cp.state()&&location.hash==='#website-redis'&&!document.hidden;
 function controls(){picker.disabled=busy;page.querySelectorAll('button').forEach(b=>b.disabled=busy||!picker.value);$('[data-save]').disabled=busy||!picker.value||(!current?.installed&&form.elements.enabled.checked);$('[data-restart]').disabled=busy||!current?.settings?.enabled;}
 function display(data,edit){
   current=data;
   const hosting=cp.state()?.accessRole==='hosting';
   form.elements.memoryMiB.max=String(data.maxMemoryMiB||(hosting?256:65536));
   $('[data-policy]').textContent=data.phpWarning||'';
   $('[data-details]').hidden=false;
   $('[data-install]').textContent=data.installed?'Redis server and CLI are installed.':hosting?
     'Redis is unavailable. Contact your hosting administrator.':
     'Redis server or CLI is missing. Install the Redis or Valkey packages for your distribution, then refresh.';
   $('[data-socket]').value=data.socket||'';
   if(edit){
     form.elements.enabled.checked=!!data.settings?.enabled;
     form.elements.memoryMiB.value=data.settings?.memoryMiB||64;
   }
   $('[data-status]').textContent=operationError||(data.running?'Redis cache is running.':data.settings?.enabled?
     'Redis is enabled but not responding. Check the service or restart the cache.':'Redis cache is disabled.');
   const names={used_memory_human:'Cache memory used',used_memory_rss_human:'Process memory',maxmemory_human:'Cache allowance',connected_clients:'Connections',keyspace_hits:'Cache hits',keyspace_misses:'Cache misses',evicted_keys:'Evicted keys',uptime_in_seconds:'Uptime (seconds)',redis_version:'Server version'};
   $('[data-metrics]').innerHTML=Object.entries(names).map(([key,label])=>{
     const metric=key==='redis_version'?(data.metrics?.valkey_version||data.metrics?.redis_version):data.metrics?.[key];
     return `<div><dt>${esc(label)}</dt><dd>${esc(metric??'Unavailable')}</dd></div>`;
   }).join('');
   controls();
 }
 function schedule(){clearTimeout(timer);if(visible()&&picker.value)timer=setTimeout(()=>{if(visible())load(false);},5000);}
 async function load(edit=true){if(busy)return;if(edit)operationError='';const id=picker.value,seq=++sequence;clearTimeout(timer);if(!id){$('[data-details]').hidden=true;$('[data-status]').textContent='Select a website.';return;}try{const data=await cp.api('/api/sites/redis?site='+encodeURIComponent(id));if(seq!==sequence||id!==picker.value)return;display(data,edit||loaded!==id);loaded=id;}catch(e){if(seq===sequence){$('[data-status]').textContent=e.message;if(edit)$('[data-details]').hidden=true;}}finally{schedule();}}
 async function mutate(method){if(busy||!picker.value)return;busy=true;operationError='';sequence++;clearTimeout(timer);controls();$('[data-status]').textContent='Applying Redis settings…';try{const data=await cp.api('/api/sites/redis?site='+encodeURIComponent(picker.value),{method,body:method==='PUT'?{enabled:form.elements.enabled.checked,memoryMiB:Number(form.elements.memoryMiB.value)}:{}});display(data,true);}catch(e){operationError=e.message;$('[data-status]').textContent=e.message;}finally{busy=false;controls();schedule();}}
 picker.onchange=()=>{loaded='';load()};form.onsubmit=e=>{e.preventDefault();mutate('PUT')};form.elements.enabled.onchange=controls;$('[data-refresh]').onclick=()=>load(false);$('[data-restart]').onclick=async()=>{if(await window.LiteCPDialogs.confirm('Restart this website’s Redis cache? Cached data may be lost. Website files and databases are preserved.',{title:'Restart Redis cache',confirmText:'Restart'}))mutate('POST')};
 function fill(state){const old=picker.value;picker.innerHTML='<option value="">Select website</option>'+(state?.sites||[]).map(s=>`<option value="${esc(s.id)}">${esc(s.domain)}</option>`).join('');if([...picker.options].some(o=>o.value===old))picker.value=old;if(loaded&&!picker.value){sequence++;loaded='';current=null;$('[data-details]').hidden=true;}controls();}
 function decorate(){document.querySelectorAll('#sitesTable [data-site-action="files"]').forEach(file=>{const actions=file.parentElement,row=file.closest('tr');if(!actions||actions.querySelector('[data-site-redis]'))return;const id=file.dataset.id||file.dataset.siteId||file.dataset.site||row?.querySelector('[data-site-backup]')?.dataset.siteBackup;if(!id)return;const b=document.createElement('button');b.type='button';b.dataset.siteRedis=id;b.title='Manage Redis cache';b.setAttribute('aria-label','Manage Redis cache');b.innerHTML='<img src="assets/sidebar/redis.svg" width="28" height="28" alt=""><span class="site-action-label">Redis</span>';const anchor=actions.querySelector('[data-site-dns]')||actions.querySelector('[data-site-action="databases"]')||file;anchor.after(b);});}
 document.addEventListener('click',e=>{const b=e.target.closest('[data-site-redis]');if(!b)return;fill(cp.state());picker.value=b.dataset.siteRedis;cp.navigate('website-redis');load();});
 const oldRender=window.LiteCPFeatures.render;window.LiteCPFeatures.render=state=>{oldRender(state);fill(state);decorate();};
 cp.hostingTools['website-redis']=state=>{
   fill(state);
   picker.value=state.sites[0]?.id||'';
   form.elements.memoryMiB.max='256';
   load();
 };
 const oldNav=window.LiteCPFeatures.navigate;window.LiteCPFeatures.navigate=(...args)=>{oldNav?.(...args);if(visible())load();else clearTimeout(timer);};window.addEventListener('hashchange',()=>{if(visible()){if(cp.state().accessRole!=='hosting')load();}else clearTimeout(timer)});document.addEventListener('visibilitychange',()=>{if(visible())load(false);else clearTimeout(timer)});
 const table=document.querySelector('#sitesTable');if(table&&typeof MutationObserver!=='undefined')new MutationObserver(decorate).observe(table,{childList:true,subtree:true});
 fill(cp.state());decorate();if(visible())cp.navigate('website-redis',false);
})();
