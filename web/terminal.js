(() => {
  "use strict";
  function createTerminal(panel) {
    const hosting = panel.dataset.terminalScope === "hosting";
    const pageName = hosting ? "hosting-terminal" : "terminal";
    const capabilitiesURL = hosting ? "/api/hosting-terminal/capabilities" : "/api/shell-capabilities";
    const sessionURL = hosting ? "/api/hosting-terminal/session" : "/api/terminal/session";
    const canUse = () => {
      const state = window.LiteCP.state();
      return state && (hosting ? state.accessRole === "hosting" : !state.accessRole);
    };
    const host = panel.querySelector("[data-terminal-screen]");
    const connect = panel.querySelector("[data-terminal-connect]");
    const disconnect = panel.querySelector("[data-terminal-disconnect]");
    const status = panel.querySelector("[data-terminal-status]");
    const fullscreen = panel.querySelector("[data-terminal-fullscreen]");
    const feedback=document.createElement('span');feedback.className='terminal-feedback';feedback.setAttribute('role','status');status.after(feedback);
    const terminal=new Terminal({cursorBlink:false,cursorStyle:"block",cursorInactiveStyle:"outline",fontSize:14,fontFamily:'Consolas, "Liberation Mono", monospace',scrollback:10000,convertEol:false,theme:{background:'#0b1017',foreground:'#dce4ed',cursor:'#f8fafc',cursorAccent:'#0b1017',selectionBackground:'#385672'}});
    const fit=new FitAddon.FitAddon();terminal.loadAddon(fit);terminal.open(host);
    host.addEventListener("pointerdown",event=>{if(event.button===0)terminal.focus();});
    let id=null,cursor=0,timer=null,pending='',sending=false,generation=0,available=false;
    let checking = false, connecting = false;
    async function checkCapabilities() {
      if (checking) return;
      checking = true;
      const token = generation;
      status.textContent = "Checking terminal availability…";
      try {
        const response = await fetch(capabilitiesURL, { credentials: "same-origin" });
        const value = await response.json();
        if (token !== generation || !canUse()) return;
        if (!response.ok) {
          const error = new Error(value.error || "Cannot check terminal availability. Reload the page to retry.");
          error.status = response.status;
          if (response.status === 401) window.LiteCP.handleError(error);
          throw error;
        }
        available = value.available === true;
        connect.disabled = !available;
        status.textContent = available ? "Disconnected" : value.reason || (hosting
          ? "The hosting terminal is unavailable."
          : "Browser terminal is unavailable. Use SSH for shell access.");
      } catch (error) {
        if (token === generation) status.textContent = error.message;
      } finally {
        if (token === generation) checking = false;
      }
    }
    const menu=document.createElement('div');menu.className='terminal-context-menu';menu.hidden=true;menu.setAttribute('role','menu');
    menu.innerHTML='<button type="button" role="menuitem" data-terminal-menu="select">Select All</button><button type="button" role="menuitem" data-terminal-menu="copy">Copy <small>Ctrl+C</small></button><button type="button" role="menuitem" data-terminal-menu="paste">Paste <small>Ctrl+V</small></button>';
    function closeMenu(){menu.hidden=true;}
    function openMenu(event) {
      event.preventDefault();
      menu.querySelector('[data-terminal-menu="copy"]').disabled = !terminal.hasSelection();
      menu.querySelector('[data-terminal-menu="paste"]').disabled = !id;

      // A transformed page or the terminal panel's overflow can clip a fixed menu.
      const container = document.fullscreenElement === panel ? panel : document.body;
      if (menu.parentElement !== container) container.append(menu);
      const gap = 8;
      const { clientWidth, clientHeight } = document.documentElement;
      menu.style.maxWidth = Math.max(1, clientWidth - gap * 2) + "px";
      menu.style.maxHeight = Math.max(1, clientHeight - gap * 2) + "px";
      menu.hidden = false;

      const { width, height } = menu.getBoundingClientRect();
      const left = event.clientX + width <= clientWidth - gap ? event.clientX : event.clientX - width;
      const top = event.clientY + height <= clientHeight - gap ? event.clientY : event.clientY - height;
      menu.style.left = Math.max(gap, Math.min(left, clientWidth - width - gap)) + "px";
      menu.style.top = Math.max(gap, Math.min(top, clientHeight - height - gap)) + "px";
      menu.querySelector('button:not(:disabled)').focus({ preventScroll: true });
    }
    async function copySelection(){
      const text=terminal.getSelection();if(!text){feedback.textContent='Select terminal text to copy.';return;}
      try{
        if(navigator.clipboard?.writeText)await navigator.clipboard.writeText(text);
        else {
          const input=document.createElement('textarea');input.value=text;input.style.position='fixed';input.style.opacity='0';panel.append(input);input.select();
          try{if(!document.execCommand('copy'))throw new Error('Clipboard unavailable');}finally{input.remove();terminal.focus();}
        }
        feedback.textContent='Selected text copied.';
      }catch(error){feedback.textContent='Copy was blocked by the browser. Allow clipboard access and try again.';}
    }
    function manualPaste(){
      const dialog=document.createElement('dialog');dialog.className='terminal-paste-dialog';
      dialog.innerHTML='<form method="dialog"><h2>Paste into terminal</h2><p>Press Ctrl+V in the box, then choose Paste.</p><textarea aria-label="Text to paste" rows="5"></textarea><div><button value="cancel">Cancel</button><button value="paste">Paste</button></div></form>';
      panel.append(dialog);dialog.addEventListener('close',()=>{if(dialog.returnValue==='paste'&&id)terminal.paste(dialog.querySelector('textarea').value);dialog.remove();terminal.focus();});dialog.showModal();dialog.querySelector('textarea').focus();
    }
    async function pasteClipboard(){
      if(!id){feedback.textContent='Connect the terminal before pasting.';return;}
      try{const text=await navigator.clipboard.readText();if(!id)return;terminal.paste(text);terminal.focus();}
      catch(error){manualPaste();}
    }
    terminal.attachCustomKeyEventHandler(event=>{
      if(event.type==='keydown'&&(event.ctrlKey||event.metaKey)&&!event.altKey&&event.key.toLowerCase()==='c'&&terminal.hasSelection()){
        event.preventDefault();copySelection();return false;
      }
      // Leave Ctrl+V to xterm's native paste event, and Ctrl+C without a
      // selection to the shell's interrupt handler. This avoids duplicate input.
      return true;
    });
    host.addEventListener('contextmenu', openMenu);
    menu.addEventListener('pointerdown',event=>event.stopPropagation());
    menu.addEventListener('click',event=>{const action=event.target.closest('[data-terminal-menu]')?.dataset.terminalMenu;if(!action)return;closeMenu();if(action==='select'){terminal.selectAll();terminal.focus();}else if(action==='copy')copySelection();else pasteClipboard();});
    menu.addEventListener('keydown',event=>{if(event.key==='Escape'){event.preventDefault();event.stopPropagation();closeMenu();terminal.focus();}if(event.key==='ArrowDown'||event.key==='ArrowUp'){event.preventDefault();const items=[...menu.querySelectorAll('button:not(:disabled)')],index=items.indexOf(document.activeElement);items[(index+(event.key==='ArrowDown'?1:items.length-1))%items.length]?.focus();}});
    document.addEventListener('pointerdown',event=>{if(!menu.contains(event.target))closeMenu();});
    window.addEventListener('resize',closeMenu);
    document.addEventListener('scroll',event=>{if(event.target!==menu)closeMenu();},true);

    const encode=text=>{const bytes=new TextEncoder().encode(text);let binary='';for(const byte of bytes)binary+=String.fromCharCode(byte);return btoa(binary);};
    async function api(method, body, query = "") {
      const token = generation;
      const response = await fetch(sessionURL + query, {
        method, credentials: "same-origin", headers: body ? { "Content-Type": "application/json" } : {},
        body: body ? JSON.stringify(body) : undefined
      });
      const value = await response.json();
      if (!response.ok) {
        const error = new Error(value.error || "Terminal connection failed");
        error.status = response.status;
        if (response.status === 401 && token === generation && canUse()) {
          available = false;
          window.LiteCP.handleError(error);
        }
        throw error;
      }
      return value;
    }
    function resize(){if(!host.getBoundingClientRect().width)return;fit.fit();if(id)api('POST',{cols:terminal.cols,rows:terminal.rows},'?id='+encodeURIComponent(id)).catch(()=>{});}
    new ResizeObserver(resize).observe(host);
    async function flush(){if(sending||!id||!pending)return;sending=true;const token=generation,session=id,text=pending.slice(0,12000);pending=pending.slice(text.length);try{await api('POST',{data:encode(text)},'?id='+encodeURIComponent(session));}catch(error){if(token===generation){pending='';status.textContent=error.message;}}finally{if(token===generation){sending=false;if(pending)flush();}}}
    terminal.onData(data=>{if(id){pending+=data;flush();}});
    async function poll(token){if(!id||token!==generation)return;try{const result=await api('GET',null,'?id='+encodeURIComponent(id)+'&cursor='+cursor);if(token!==generation)return;if(result.reset)terminal.write('\r\n[Older output was trimmed]\r\n');if(result.data)terminal.write(Uint8Array.from(atob(result.data),char=>char.charCodeAt(0)));cursor=result.cursor;if(result.closed){id=null;disconnect.disabled=true;connect.disabled=false;status.textContent='Shell exited';return;}timer=setTimeout(()=>poll(token),hosting?250:100);}catch(error){if(token!==generation)return;status.textContent=error.message;id=null;disconnect.disabled=true;connect.disabled=false;}}
    connect.onclick = async () => {
      if (!canUse() || !available || connect.disabled) return;
      const token = ++generation;
      connecting = true;
      connect.disabled = true;
      status.textContent = "Connecting…";
      try {
        if (location.protocol !== "https:") throw new Error(hosting
          ? "Open the panel using HTTPS before connecting to the hosting terminal."
          : "Open the panel using HTTPS before entering the root password.");
        let session;
        if (hosting) {
          session = await api("POST", {});
        } else {
          let password = await window.LiteCPDialogs.prompt("Enter this server’s root password to open a terminal.", "", {
            title: "Root authentication", label: "Root password", type: "password", required: true,
            maxLength: 4096, confirmText: "Connect", dismissOnNavigation: true
          });
          try {
            if (token !== generation || !canUse()) return;
            if (password === null) {
              status.textContent = "Disconnected";
              return;
            }
            session = await api("POST", { password });
          } finally {
            password = "";
          }
        }
        if (token !== generation || !canUse()) {
          closeSession(session.id);
          return;
        }
        id = session.id;
        cursor = 0;
        pending = "";
        sending = false;
        terminal.reset();
        disconnect.disabled = false;
        status.textContent = "Connected";
        resize();
        terminal.focus();
        poll(token);
      } catch (error) {
        if (token === generation) status.textContent = error.message;
      } finally {
        if (token === generation) {
          connecting = false;
          connect.disabled = !!id || !available;
        }
      }
    };
    disconnect.onclick = async () => {
      if (!id || !canUse()) return;
      const token = generation;
      disconnect.disabled = true;
      try {
        await api("DELETE", null, "?id=" + encodeURIComponent(id));
        if (token !== generation) return;
        generation++;
        clearTimeout(timer);
        id = null;
        pending = "";
        sending = false;
        status.textContent = "Disconnected";
        connect.disabled = false;
      } catch (error) {
        if (token !== generation) return;
        disconnect.disabled = false;
        status.textContent = error.message;
      }
    };
    panel.querySelector('[data-terminal-clear]').onclick=()=>{terminal.clear();terminal.focus();};
    function toggleExpandedTerminal() {
      closeMenu();
      const expanded=panel.classList.toggle('terminal-expanded');
      fullscreen.textContent=expanded?'Exit full screen':'Full screen';
      feedback.textContent=expanded?'Expanded within this browser window. Press Escape to exit.':'';
      resize();terminal.focus();
    }
    fullscreen.onclick=async()=>{
      if(panel.classList.contains('terminal-expanded')){toggleExpandedTerminal();return;}
      try{
        if(document.fullscreenElement===panel)await document.exitFullscreen();else await panel.requestFullscreen();
        feedback.textContent='';resize();terminal.focus();
      }catch(error){toggleExpandedTerminal();}
    };
    document.addEventListener('keydown',event=>{if(event.key==='Escape'&&panel.classList.contains('terminal-expanded'))toggleExpandedTerminal();});
    document.addEventListener('fullscreenchange',()=>{closeMenu();fullscreen.textContent=document.fullscreenElement===panel?'Exit full screen':'Full screen';resize();});

    function closeSession(session) {
      if (session && canUse()) fetch(sessionURL + "?id=" + encodeURIComponent(session), {
        method: "DELETE", credentials: "same-origin", keepalive: true
      }).catch(() => {});
    }
    window.addEventListener("beforeunload", () => closeSession(id));

    function reset() {
      closeSession(id);
      generation++;
      clearTimeout(timer);
      id = null;
      available = checking = connecting = sending = false;
      pending = "";
      connect.disabled = disconnect.disabled = true;
      closeMenu();
      if (document.fullscreenElement === panel) document.exitFullscreen().catch(() => {});
      if (panel.classList.contains("terminal-expanded")) panel.classList.remove("terminal-expanded");
      fullscreen.textContent = "Full screen";
      status.textContent = "Disconnected";
      feedback.textContent = "";
      terminal.reset();
    }
    return {
      reset,
      navigate(page) {
        if (page !== pageName) closeMenu();
        if (!canUse() || hosting && page !== pageName) {
          if (id || available || checking || connecting) reset();
        } else if (page === pageName && !id && !available) {
          checkCapabilities();
        }
      }
    };
  }

  const terminals = [...document.querySelectorAll("[data-terminal-scope]")].map(createTerminal);
  window.LiteCPTerminals = {
    navigate: page => terminals.forEach(terminal => terminal.navigate(page)),
    reset: () => terminals.forEach(terminal => terminal.reset())
  };
  window.LiteCPTerminals.navigate(location.hash.slice(1));
})();
