// fork_overlay.js is a classic script loaded after the bundle. The bundle is an
// IIFE, so a dashboard function the overlay calls must be put on globalThis by
// legacy.js, or the page throws a ReferenceError and the Home view stays empty.
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { afterEach, describe, expect, it } from 'vitest';

await import('../legacy.js');

const webDir = resolve(process.cwd(), '..');
const overlay = readFileSync(resolve(webDir, 'static/fork_overlay.js'), 'utf8');
const legacy = readFileSync(resolve(webDir, 'frontend/legacy.js'), 'utf8');

// Indirect eval runs in global scope and cannot see legacy.js module scope, like
// the page. Its const bindings stay inside the eval, while script-level ones are
// visible to the bundle, so they become var here.
(0, eval)(overlay.replace(/^const /gm, 'var '));

afterEach(() => {
  document.body.innerHTML = '';
});

describe('fork overlay', () => {
  it('only uses dashboard names that legacy.js exposes', () => {
    const declared = [...legacy.matchAll(/^(?:async )?(?:function|const|let|var|class)\s+([\w$]+)/gm)].map((m) => m[1]);
    const used = new Set(overlay.replace(/^\s*\/\/.*$/gm, '').match(/(?<![.\w$])[A-Za-z_$][\w$]*/g));
    const needed = declared.filter((name) => used.has(name));
    expect(needed).toContain('isProviderTelemetryEnabled');
    expect(needed.filter((name) => !(name in globalThis))).toEqual([]);
  });

  it('renders a grouped multi-account card on the Home view', () => {
    document.body.innerHTML = '<div id="provider-tabs"><a class="provider-tab" data-provider="antigravity"></a></div>'
      + '<div id="all-providers-container"></div>';
    const snapshotAt = new Date().toISOString();
    globalThis.State.allProvidersCurrent = {
      antigravityAccounts: [
        { accountId: 1, accountName: 'work', snapshotAt, quotas: [] },
        { accountId: 2, accountName: 'personal', snapshotAt, quotas: [] },
      ],
    };
    globalThis.renderAllProvidersView();
    const names = [...document.querySelectorAll('.homepage-harness-account-name > span:first-child')].map((el) => el.textContent);
    expect(names).toEqual(['work', 'personal']);
  });
});
