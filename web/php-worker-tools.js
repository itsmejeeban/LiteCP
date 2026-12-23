(() => {
  'use strict';
  const cp = window.LiteCP;
  const esc = cp.escapeHTML;
  const statuses = {
    passed: 'Check passed.',
    policy_denied: 'Blocked by the executable or PHP subprocess policy.',
    executable_unavailable: 'The executable is missing or unreadable by the PHP worker.',
    startup_failed: 'The check could not start.',
    timeout: 'The check timed out.',
    unexpected_response: 'The exit code or response did not match.',
    output_limit: 'The check exceeded its output limit.'
  };

  function setup(editor) {
    const disclosure = editor.querySelector('[data-worker-settings]');
    const worker = editor.querySelector('[data-worker-controls]');
    if (!disclosure || !worker) return;
    worker.insertAdjacentHTML('beforeend', '<fieldset><legend>Custom worker variables</legend><div data-worker-custom></div><button type="button" data-add-variable class="button button-secondary">Add variable</button></fieldset>');
    editor.insertAdjacentHTML('afterend', '<section class="settings-body" data-php-checks hidden><h2>Private executable checks</h2><p data-check-status role="status"></p><div data-check-list></div><details data-check-registration><summary>Register a check</summary><form data-check-create><label class="field">Name<input name="checkName" required maxlength="80"></label><label class="field">Private executable<input name="executable" required maxlength="1024"></label><label class="field">Arguments, one per line<textarea name="args" rows="3" maxlength="4096"></textarea></label><label class="field">Test input<textarea name="checkInput" rows="3" maxlength="4096"></textarea></label><label class="field">Timeout in seconds<input name="timeout" type="number" value="4" min="1" max="10" required></label><label class="field">Expected exit code<input name="exitCode" type="number" value="0" min="0" max="255" required></label><label><input name="matchResponse" type="checkbox"> Match exact response</label><label class="field">Expected response<textarea name="response" rows="3" maxlength="4096"></textarea></label><button class="button button-primary">Register check</button></form></details></section>');
    const custom = worker.querySelector('[data-worker-custom]');
    const checks = editor.parentElement.querySelector('[data-php-checks]');
    const checkStatus = checks.querySelector('[data-check-status]');
    const list = checks.querySelector('[data-check-list]');
    const form = checks.querySelector('[data-check-create]');
    let siteID = '', canRegister = false;
    let generation = 0;
    const endpoint = id => '/api/sites/php-health?siteId=' + encodeURIComponent(id);

    function appendVariable(variable = {}) {
      if (variable.protected) {
        custom.insertAdjacentHTML('beforeend', `<p><code>${esc(variable.name)}</code> · Set by the panel administrator</p>`);
        return;
      }
      custom.insertAdjacentHTML('beforeend', `<div class="form-grid" data-custom-row>
        <label class="field">Name<input data-variable-name value="${esc(variable.name || '')}" maxlength="64" required></label>
        <label class="field">Value<input data-variable-value type="${variable.sensitive ? 'password' : 'text'}" value="${esc(variable.sensitive ? '' : variable.value || '')}" maxlength="512" placeholder="${variable.sensitive ? 'Leave blank to keep saved value' : ''}" autocomplete="off"></label>
        <label><input type="checkbox" data-sensitive${variable.sensitive ? ' checked' : ''}> Sensitive</label>
        <button type="button" class="button button-secondary" data-remove-variable>Remove variable</button>
      </div>`);
    }
    worker.querySelector('[data-add-variable]').onclick = () => {
      if (custom.querySelectorAll('[data-custom-row]').length < 12) appendVariable();
    };
    custom.onclick = event => event.target.closest('[data-remove-variable]')?.closest('[data-custom-row]').remove();
    custom.onchange = event => {
      if (event.target.matches('[data-sensitive]')) {
        event.target.closest('[data-custom-row]').querySelector('[data-variable-value]').type = event.target.checked ? 'password' : 'text';
      }
    };

    async function refreshChecks() {
      const id = siteID, request = ++generation;
      list.innerHTML = '';
      try {
        const items = await cp.api(endpoint(id));
        if (request !== generation) return;
        list.innerHTML = items.map(item => `<p><strong>${esc(item.name)}</strong> <button type="button" class="button button-secondary" data-run-check="${esc(item.id)}">Run check</button> ${canRegister ? `<button type="button" class="button button-secondary" data-remove-check="${esc(item.id)}">Remove</button>` : ''}</p>`).join('') || '<p>No private checks registered.</p>';
      } catch (error) {
        if (request === generation) checkStatus.textContent = error.message;
      }
    }

    form.onsubmit = async event => {
      event.preventDefault();
      const id = siteID;
      if (!id) return;
      const values = form.elements;
      const spec = {
        executable: values.executable.value,
        arguments: values.args.value ? values.args.value.replace(/\r\n/g, '\n').split('\n') : [],
        input: values.checkInput.value,
        timeoutSeconds: Number(values.timeout.value),
        expectedExitCode: Number(values.exitCode.value)
      };
      if (values.matchResponse.checked) spec.expectedResponse = values.response.value;
      const button = form.querySelector('button');
      button.disabled = true;
      try {
        await cp.api(endpoint(id), {method: 'PUT', body: {name: values.checkName.value, spec}});
        if (id !== siteID) return;
        checkStatus.textContent = 'Private check registered.';
        form.reset();
        await refreshChecks();
      } catch (error) {
        if (id === siteID) checkStatus.textContent = error.message;
      } finally {
        button.disabled = false;
      }
    };

    list.onclick = async event => {
      const run = event.target.closest('[data-run-check]');
      const remove = event.target.closest('[data-remove-check]');
      const button = run || remove;
      const id = siteID;
      if (!button || !id) return;
      button.disabled = true;
      try {
        if (run) {
          checkStatus.textContent = 'Running check…';
          const result = await cp.api('/api/sites/php-health/run?siteId=' + encodeURIComponent(id), {method: 'POST', body: {id: run.dataset.runCheck}});
          if (id === siteID) checkStatus.textContent = statuses[result.status] || 'Check failed.';
        } else {
          await cp.api(endpoint(id) + '&id=' + encodeURIComponent(remove.dataset.removeCheck), {method: 'DELETE'});
          if (id === siteID) {
            checkStatus.textContent = 'Check removed.';
            await refreshChecks();
          }
        }
      } catch (error) {
        if (id === siteID) checkStatus.textContent = error.message;
      } finally {
        button.disabled = false;
      }
    };

    disclosure.addEventListener('toggle', () => { checks.hidden = !siteID || !disclosure.open; });

    return {
      render(data, id) {
        custom.innerHTML = '';
        (data?.worker?.customEnvironment || []).forEach(appendVariable);
        form.reset();
        generation++;
        canRegister = data?.workerAccess === 'owner';
        checks.querySelector('[data-check-registration]').hidden = !canRegister;
        siteID = (canRegister || data?.workerAccess === 'hosting') && data.version !== '7.3' ? id : '';
        checkStatus.textContent = '';
        list.innerHTML = '';
        checks.hidden = !siteID || !disclosure.open;
        if (siteID) refreshChecks();
      },
      variables() {
        return [...custom.querySelectorAll('[data-custom-row]')].map(row => {
          const name = row.querySelector('[data-variable-name]').value.trim();
          const sensitive = row.querySelector('[data-sensitive]').checked;
          const value = row.querySelector('[data-variable-value]').value;
          return sensitive && value === '' ? {name, sensitive} : {name, sensitive, value};
        });
      }
    };
  }

  window.LiteCPPHPWorkerTools = {setup};
})();
