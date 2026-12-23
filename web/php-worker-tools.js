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
    const checks = editor.parentElement.querySelector('[data-php-checks]');
    checks.insertAdjacentHTML('beforeend', `
      <section>
        <h3>Approved checks</h3>
        <p data-approved-check-status role="status"></p>
        <div data-approved-check-list hidden></div>
        <form data-use-approved-check hidden>
          <label class="field">Approved check<select name="templateId" required></select></label>
          <button type="submit" class="button button-primary">Register approved check</button>
        </form>
      </section>`);
    const custom = worker.querySelector('[data-worker-custom]');
    const checkStatus = checks.querySelector('[data-check-status]');
    const list = checks.querySelector('[data-check-list]');
    const form = checks.querySelector('[data-check-create]');
    const approvedStatus = checks.querySelector('[data-approved-check-status]');
    const approvedList = checks.querySelector('[data-approved-check-list]');
    const approvedForm = checks.querySelector('[data-use-approved-check]');
    const approvedSelect = approvedForm.elements.templateId;
    const approvedButton = approvedForm.querySelector('button');
    let siteID = '', isOwner = false;
    let view = 0, refresh = 0;
    const siteQuery = id => '?siteId=' + encodeURIComponent(id);
    const endpoint = id => '/api/sites/php-health' + siteQuery(id);
    const templatesEndpoint = id => '/api/sites/php-health/templates' + siteQuery(id);
    const registrationEndpoint = id => '/api/sites/php-health/register' + siteQuery(id);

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
      const id = siteID, request = ++refresh;
      list.innerHTML = '';
      approvedList.innerHTML = '';
      approvedForm.hidden = true;
      approvedStatus.textContent = 'Loading approved checks…';
      const [registered, templates] = await Promise.allSettled([
        cp.api(endpoint(id)),
        cp.api(templatesEndpoint(id))
      ]);
      if (request !== refresh) return;
      const items = registered.status === 'fulfilled' ? registered.value : [];
      const approvals = templates.status === 'fulfilled' ? templates.value : [];
      const approvedIDs = new Set(approvals.map(item => item.id));
      if (registered.status === 'rejected') {
        list.textContent = registered.reason.message;
      } else {
        list.innerHTML = items.map(item => {
          const revoked = item.templateId && templates.status === 'fulfilled' && !approvedIDs.has(item.templateId);
          const run = revoked ? '<span>Approval revoked</span>' : `<button type="button" class="button button-secondary" data-run-check="${esc(item.id)}">Run check</button>`;
          const remove = isOwner || item.templateId ? `<button type="button" class="button button-secondary" data-remove-check="${esc(item.id)}">Remove</button>` : '';
          const approve = isOwner && !item.templateId ? `<button type="button" class="button button-secondary" data-approve-check="${esc(item.id)}" data-check-name="${esc(item.name)}">Approve for reuse</button>` : '';
          return `<p><strong>${esc(item.name)}</strong> ${run} ${approve} ${remove}</p>`;
        }).join('') || '<p>No private checks registered.</p>';
      }
      if (templates.status === 'rejected') {
        approvedStatus.textContent = templates.reason.message;
        return;
      }
      if (isOwner) {
        approvedList.innerHTML = approvals.map(item => `<p><strong>${esc(item.name)}</strong> <button type="button" class="button button-secondary" data-revoke-approval="${esc(item.id)}">Revoke approval</button></p>`).join('');
        approvedStatus.textContent = approvals.length ? '' : 'No checks approved for reuse.';
        return;
      }
      const registeredIDs = new Set(items.map(item => item.templateId));
      const available = approvals.filter(item => !registeredIDs.has(item.id));
      approvedStatus.textContent = !approvals.length ? 'No checks approved for reuse.' :
        !available.length ? 'All approved checks are registered for this website.' : '';
      approvedSelect.innerHTML = available.map(item => `<option value="${esc(item.id)}">${esc(item.name)}</option>`).join('');
      approvedForm.hidden = !available.length;
    }

    form.onsubmit = async event => {
      event.preventDefault();
      const id = siteID, currentView = view;
      if (!id || !isOwner) return;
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
        if (currentView !== view) return;
        checkStatus.textContent = 'Private check registered.';
        form.reset();
        await refreshChecks();
      } catch (error) {
        if (currentView === view) checkStatus.textContent = error.message;
      } finally {
        button.disabled = false;
      }
    };

    approvedForm.onsubmit = async event => {
      event.preventDefault();
      const id = siteID, currentView = view;
      const approvedID = approvedSelect.value;
      if (!id || isOwner || !approvedID || approvedButton.disabled) return;
      approvedButton.disabled = true;
      try {
        await cp.api(registrationEndpoint(id), {method: 'POST', body: {id: approvedID}});
        if (currentView !== view) return;
        checkStatus.textContent = 'Approved check registered.';
        await refreshChecks();
      } catch (error) {
        if (currentView === view) checkStatus.textContent = error.message;
      } finally {
        approvedButton.disabled = false;
      }
    };

    approvedList.onclick = async event => {
      const revoke = event.target.closest('[data-revoke-approval]');
      const id = siteID, currentView = view;
      if (!revoke || !id || !isOwner || revoke.disabled) return;
      revoke.disabled = true;
      try {
        const confirmed = await window.LiteCPDialogs.confirm(
          'Revoking this approval prevents future runs through this approval on every website.',
          {title: 'Revoke check approval', confirmText: 'Revoke approval'}
        );
        if (!confirmed || currentView !== view) return;
        await cp.api(templatesEndpoint(id) + '&id=' + encodeURIComponent(revoke.dataset.revokeApproval), {method: 'DELETE'});
        if (currentView !== view) return;
        checkStatus.textContent = 'Check approval revoked.';
        await refreshChecks();
      } catch (error) {
        if (currentView === view) checkStatus.textContent = error.message;
      } finally {
        revoke.disabled = false;
      }
    };

    list.onclick = async event => {
      const run = event.target.closest('[data-run-check]');
      const remove = event.target.closest('[data-remove-check]');
      const approve = event.target.closest('[data-approve-check]');
      const button = run || remove || approve;
      const id = siteID, currentView = view;
      if (!button || !id || button.disabled) return;
      button.disabled = true;
      try {
        if (run) {
          checkStatus.textContent = 'Running check…';
          const result = await cp.api('/api/sites/php-health/run' + siteQuery(id), {method: 'POST', body: {id: run.dataset.runCheck}});
          if (currentView === view) checkStatus.textContent = statuses[result.status] || 'Check failed.';
          return;
        }
        if (approve && isOwner) {
          const name = await window.LiteCPDialogs.prompt(
            'Hosting users can register this fixed check when the approved executable is installed for their website.',
            approve.dataset.checkName,
            {title: 'Approve check for reuse', label: 'Check name', required: true, confirmText: 'Approve check'}
          );
          if (!name?.trim() || currentView !== view) return;
          await cp.api(templatesEndpoint(id), {method: 'PUT', body: {id: approve.dataset.approveCheck, name: name.trim()}});
          if (currentView !== view) return;
          checkStatus.textContent = 'Check approved for reuse.';
        } else if (remove) {
          const path = isOwner ? endpoint(id) : registrationEndpoint(id);
          await cp.api(path + '&id=' + encodeURIComponent(remove.dataset.removeCheck), {method: 'DELETE'});
          if (currentView !== view) return;
          checkStatus.textContent = 'Check removed.';
        } else {
          return;
        }
        await refreshChecks();
      } catch (error) {
        if (currentView === view) checkStatus.textContent = error.message;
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
        view++;
        refresh++;
        isOwner = data?.workerAccess === 'owner';
        checks.querySelector('[data-check-registration]').hidden = !isOwner;
        siteID = (isOwner || data?.workerAccess === 'hosting') && data.version !== '7.3' ? id : '';
        checkStatus.textContent = '';
        list.innerHTML = '';
        approvedStatus.textContent = '';
        approvedList.innerHTML = '';
        approvedList.hidden = !isOwner;
        approvedForm.hidden = true;
        approvedSelect.innerHTML = '';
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
