// Home loading: quotas never wait for the integrations card, a failed first load
// offers a retry, and values nobody reported are not drawn as 0%.
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

await import('../legacy.js');
// See fork_overlay.test.js: script-level consts must be visible to legacy.js.
(0, eval)(readFileSync(resolve(process.cwd(), '../static/fork_overlay.js'), 'utf8').replace(/^const /gm, 'var '));

const { State, fetchCurrent, normalizeBothQuotas, renderHomepageMetricsHTML, chartAccountLabel, markHistoryFailureStale, requestAccountChanged } = globalThis;
const initialState = structuredClone(State);
const container = () => document.getElementById('all-providers-container');
const json = (body) => ({ ok: true, status: 200, json: async () => body });

beforeEach(() => {
  document.body.innerHTML = '<div id="provider-tabs"><a class="provider-tab" data-provider="mistral"></a>'
    + '<a class="provider-tab" data-provider="api-integrations"></a></div>'
    + '<div id="all-providers-container">Loading provider cards...</div>';
});
afterEach(() => {
  if (State.homepageResetInterval) clearInterval(State.homepageResetInterval);
  if (State.homepageMasonryObserver) State.homepageMasonryObserver.disconnect();
  for (const key of Object.keys(State)) delete State[key];
  Object.assign(State, structuredClone(initialState));
  document.body.innerHTML = '';
  vi.unstubAllGlobals();
});

const current = { mistral: { snapshotAt: new Date().toISOString(), quotas: [{ name: 'api_included', utilization: 40 }] } };

describe('Home loading', () => {
  it('shows quotas while the integrations request is still open, then adds its card', async () => {
    let answer;
    const fetchMock = vi.fn((url) => (url.includes('api-integrations')
      ? new Promise((done) => { answer = () => done(json({ mybot: { requestCount: 7 } })); })
      : Promise.resolve(json(current))));
    vi.stubGlobal('fetch', fetchMock);
    await fetchCurrent();
    await vi.waitFor(() => expect(container().querySelector('[data-provider="mistral"]')).not.toBeNull());
    expect(container().querySelector('[data-provider="api-integrations"]')).toBeNull();
    answer();
    await vi.waitFor(() => expect(container().querySelector('[data-provider="api-integrations"]')).not.toBeNull());
    expect(fetchMock.mock.calls.some(([url]) => url.includes('/health'))).toBe(false);
  });

  it('does not request integrations without their tab', async () => {
    document.querySelector('[data-provider="api-integrations"]').remove();
    const fetchMock = vi.fn(async () => json(current));
    vi.stubGlobal('fetch', fetchMock);
    await fetchCurrent();
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  it('offers a retry when the first load fails, and keeps cards when a later one does', async () => {
    let up = false;
    vi.stubGlobal('fetch', vi.fn(async (url) => {
      if (!up) throw new Error('offline');
      return json(url.includes('api-integrations') ? {} : current);
    }));
    await fetchCurrent();
    expect(container().textContent).toContain('Could not load');
    up = true;
    container().querySelector('#home-retry').click();
    await vi.waitFor(() => expect(container().querySelector('[data-provider="mistral"]')).not.toBeNull());
    up = false;
    await fetchCurrent();
    expect(container().querySelector('[data-provider="mistral"]')).not.toBeNull();
    expect(container().querySelector('#home-retry')).toBeNull();
  });
});

describe('Zenmux on Home', () => {
  const render = (quota) => {
    const el = document.createElement('div');
    el.innerHTML = renderHomepageMetricsHTML(normalizeBothQuotas('zenmux', { quotas: [quota] }));
    return { value: el.querySelector('.homepage-harness-value').textContent, bar: el.querySelector('.homepage-harness-track span') };
  };

  it('shows the reported usage', () => {
    const { value, bar } = render({ name: 'weekly', utilization: 25, used: 50, limit: 200 });
    expect(value).toBe('50 / 200');
    expect(bar.style.width).toBe('25.0%');
  });

  it('keeps unknown usage and the monthly cap from reading as 0%', () => {
    const unknown = render({ name: 'weekly', utilizationUnknown: true, used: null, limit: 200 });
    expect(unknown).toEqual({ value: 'Unavailable', bar: null });
    const monthly = render({ name: 'monthly', utilizationUnknown: true, limit: 900 });
    expect(monthly).toEqual({ value: 'Limit 900 flows', bar: null });
  });
});

describe('Antigravity account switch', () => {
  it('says whose lines stay on the chart when the new account fails to load', () => {
    document.body.innerHTML = '<div id="quota-grid-antigravity"></div><div class="chart-container"></div>';
    State.providerAccounts = { antigravity: [{ id: 1, name: 'work' }, { id: 2, name: 'home', alias: 'Personal' }] };
    State.providerAccount = { antigravity: 1 };
    State.currentRange = '6h';
    State.chart = { renderKey: { provider: 'antigravity', account: 1, accountLabel: chartAccountLabel('antigravity'), range: '6h' } };
    State.providerAccount.antigravity = 2;
    expect(requestAccountChanged('antigravity', 1)).toBe(true);
    markHistoryFailureStale('antigravity', '6h', State.historyRequestSeq, 2);
    expect(document.getElementById('chart-stale-dot').title).toBe('Showing work data - Personal failed to load');
  });
});
