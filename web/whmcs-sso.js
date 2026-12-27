(() => {
  'use strict';

  const endpoint = location.pathname;
  const fromWHMCS = endpoint === '/api/whmcs/sso';
  const launcher = fromWHMCS ? 'WHMCS' : 'the app that opened LiteCP';
  const status = document.getElementById('sso-status');
  const form = document.getElementById('sso-factor-form');
  const codeInput = document.getElementById('sso-factor-code');
  const codeError = document.getElementById('sso-factor-error');
  const submit = document.getElementById('sso-factor-submit');
  const codePrompt = 'Enter the six-digit code from your LiteCP authenticator app.';
  let challenge = '';

  function fail(message) {
    challenge = '';
    form.hidden = true;
    status.textContent = `${message} Open a new sign-in from ${launcher}.`;
    status.focus();
  }

  function openPanel() {
    challenge = '';
    form.hidden = true;
    status.textContent = 'Opening LiteCP…';
    location.replace('/');
  }

  async function redeem(body) {
    const response = await fetch(endpoint, {
      method: 'POST',
      credentials: 'same-origin',
      cache: 'no-store',
      redirect: 'error',
      headers: {'Content-Type': 'application/json'},
      body: JSON.stringify(body)
    });
    return {status: response.status, data: await response.json()};
  }

  function failRequest(statusCode) {
    fail(statusCode === 429 ? 'Too many sign-in attempts. Wait before trying again.' : 'Sign-in failed or expired.');
  }

  function showCodeError(message) {
    status.textContent = codePrompt;
    codeError.textContent = message;
    codeInput.setAttribute('aria-invalid', 'true');
    codeInput.focus();
  }

  const digits = Array.from({length: 6}, (_, i) => document.getElementById('digit-' + i));
  function renderDigits() {
    const active = Math.min(codeInput.selectionStart ?? codeInput.value.length, 5);
    digits.forEach((box, i) => {
      box.textContent = codeInput.value[i] || '';
      if (i === active) box.setAttribute('data-active', '');
      else box.removeAttribute('data-active');
    });
  }
  for (const event of ['focus', 'keyup', 'select', 'click']) codeInput.addEventListener(event, renderDigits);
  codeInput.addEventListener('click', event => {
    const bounds = codeInput.getBoundingClientRect();
    const i = Math.floor((event.clientX - bounds.left) * 6 / bounds.width);
    if (event.detail && i >= 0 && i < 6) codeInput.setSelectionRange(i, i + 1);
    renderDigits();
  });
  codeInput.addEventListener('input', () => {
    renderDigits();
    codeError.textContent = '';
    codeInput.removeAttribute('aria-invalid');
  });

  form.addEventListener('submit', async event => {
    event.preventDefault();
    if (form.hidden || submit.disabled || !challenge) return;

    const code = codeInput.value;
    if (!/^[0-9]{6}$/.test(code)) {
      showCodeError('Enter a six-digit authenticator code.');
      return;
    }

    submit.disabled = true;
    form.setAttribute('aria-busy', 'true');
    codeInput.value = '';
    renderDigits();
    codeError.textContent = '';
    status.textContent = 'Verifying your code…';
    try {
      const response = await redeem({code, challenge});
      if (response.status === 200 && response.data?.ok === true) {
        openPanel();
      } else if (response.status === 401 && response.data?.twoFactorRequired === true) {
        showCodeError(response.data.error || 'That code was not accepted. Try a new authenticator code.');
      } else {
        failRequest(response.status);
      }
    } catch {
      fail('LiteCP could not verify your code.');
    } finally {
      submit.disabled = false;
      form.removeAttribute('aria-busy');
    }
  });

  async function start() {
    if (!fromWHMCS && endpoint !== '/api/sso') {
      fail('Sign-in is unavailable at this address.');
      return;
    }
    const ticket = location.hash.slice(1);
    // Remove the bearer ticket before any request or navigation.
    history.replaceState(null, '', endpoint);
    if (!/^[A-Za-z0-9_-]{40,128}$/.test(ticket)) {
      fail('The sign-in ticket is missing or invalid.');
      return;
    }

    try {
      const response = await redeem({ticket});
      if (response.status === 200 && response.data?.ok === true) {
        openPanel();
      } else if (response.status === 202 && response.data?.twoFactorRequired === true &&
                 typeof response.data.challenge === 'string' && response.data.challenge) {
        challenge = response.data.challenge;
        status.textContent = codePrompt;
        const {maskedHostname, maskedIP} = response.data;
        if (maskedHostname && maskedIP) {
          document.getElementById('sso-server').textContent = 'Server hostname: ' + maskedHostname + '\nServer IP: ' + maskedIP;
        }
        renderDigits();
        form.hidden = false;
        codeInput.focus();
      } else {
        failRequest(response.status);
      }
    } catch {
      fail('LiteCP could not start sign-in.');
    }
  }

  void start();
})();
