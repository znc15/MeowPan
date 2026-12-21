import assert from 'node:assert/strict';
import { registerHooks } from 'node:module';
import test from 'node:test';

registerHooks({
  resolve(specifier, context, nextResolve) {
    try {
      return nextResolve(specifier, context);
    } catch (err) {
      if (specifier.startsWith('.') && !specifier.endsWith('.ts')) {
        return nextResolve(`${specifier}.ts`, context);
      }
      throw err;
    }
  },
});

const { requestRaw } = await import('../src/lib/api.ts');

function jsonResponse(body) {
  return new Response(JSON.stringify(body), {
    status: 200,
    headers: { 'Content-Type': 'application/json' },
  });
}

function makeDeferredFetch() {
  const calls = [];
  const originalFetch = globalThis.fetch;
  globalThis.fetch = (_url, init = {}) => {
    const signal = init.signal;
    let resolve;
    let reject;
    const promise = new Promise((res, rej) => {
      resolve = res;
      reject = rej;
    });
    const onAbort = () => {
      reject(signal.reason ?? new DOMException('signal is aborted without reason', 'AbortError'));
    };
    if (signal?.aborted) {
      onAbort();
    } else {
      signal?.addEventListener('abort', onAbort, { once: true });
    }
    const call = {
      signal,
      resolve: (body) => {
        signal?.removeEventListener('abort', onAbort);
        resolve(jsonResponse(body));
      },
      reject: (err) => {
        signal?.removeEventListener('abort', onAbort);
        reject(err);
      },
    };
    calls.push(call);
    return promise;
  };
  return {
    calls,
    restore() {
      globalThis.fetch = originalFetch;
    },
  };
}

test('single waiter abort followed synchronously by same GET starts a fresh fetch', async () => {
  const mock = makeDeferredFetch();
  try {
    const c1 = new AbortController();
    const p1 = requestRaw('/api/v1/jobs?page=1&test=sync-reentry', { signal: c1.signal });
    assert.equal(mock.calls.length, 1);

    // Abort the only waiter and immediately re-request synchronously in the same turn.
    c1.abort();
    const c2 = new AbortController();
    const p2 = requestRaw('/api/v1/jobs?page=1&test=sync-reentry', { signal: c2.signal });

    assert.equal(mock.calls.length, 2);
    assert.equal(mock.calls[0].signal.aborted, true);
    assert.equal(mock.calls[1].signal.aborted, false);

    mock.calls[1].resolve({ data: { items: ['ok'] } });

    await assert.rejects(p1, (err) => err?.name === 'AbortError');
    const result = await p2;
    assert.deepEqual(result, { data: { items: ['ok'] } });
  } finally {
    mock.restore();
  }
});

test('two concurrent waiters: first aborts, shared fetch continues and second resolves', async () => {
  const mock = makeDeferredFetch();
  try {
    const c1 = new AbortController();
    const c2 = new AbortController();
    const p1 = requestRaw('/api/v1/jobs?page=1&test=two-waiters', { signal: c1.signal });
    const p2 = requestRaw('/api/v1/jobs?page=1&test=two-waiters', { signal: c2.signal });

    assert.equal(mock.calls.length, 1);

    c1.abort();
    assert.equal(mock.calls[0].signal.aborted, false);

    mock.calls[0].resolve({ data: { count: 2 } });

    await assert.rejects(p1, (err) => err?.name === 'AbortError');
    const result = await p2;
    assert.deepEqual(result, { data: { count: 2 } });
  } finally {
    mock.restore();
  }
});

test('pre-aborted caller signal rejects immediately without starting fetch or disturbing active waiter', async () => {
  const mock = makeDeferredFetch();
  try {
    const preAborted = new AbortController();
    preAborted.abort();

    // No active waiter: must not start a fetch.
    await assert.rejects(
      requestRaw('/api/v1/jobs?page=1&test=pre-aborted-idle', { signal: preAborted.signal }),
      (err) => err?.name === 'AbortError',
    );
    assert.equal(mock.calls.length, 0);

    // Active waiter present: must not start a new fetch or abort the active one.
    const active = new AbortController();
    const pActive = requestRaw('/api/v1/jobs?page=1&test=pre-aborted-active', {
      signal: active.signal,
    });
    assert.equal(mock.calls.length, 1);

    await assert.rejects(
      requestRaw('/api/v1/jobs?page=1&test=pre-aborted-active', { signal: preAborted.signal }),
      (err) => err?.name === 'AbortError',
    );
    assert.equal(mock.calls.length, 1);
    assert.equal(mock.calls[0].signal.aborted, false);

    mock.calls[0].resolve({ data: { active: true } });
    const result = await pActive;
    assert.deepEqual(result, { data: { active: true } });
  } finally {
    mock.restore();
  }
});

test('aborting all waiters emits zero unhandledRejection events', async () => {
  const mock = makeDeferredFetch();
  const unhandled = [];
  const onUnhandled = (reason) => {
    unhandled.push(reason);
  };
  process.on('unhandledRejection', onUnhandled);
  try {
    const c1 = new AbortController();
    const c2 = new AbortController();
    const p1 = requestRaw('/api/v1/jobs?page=1&test=unhandled', { signal: c1.signal });
    const p2 = requestRaw('/api/v1/jobs?page=1&test=unhandled', { signal: c2.signal });

    assert.equal(mock.calls.length, 1);

    c1.abort();
    c2.abort();

    await assert.rejects(p1, (err) => err?.name === 'AbortError');
    await assert.rejects(p2, (err) => err?.name === 'AbortError');

    // Flush microtasks and a macrotask turn so any unhandledRejection would surface.
    await new Promise((r) => setTimeout(r, 20));
    assert.equal(unhandled.length, 0);
  } finally {
    process.off('unhandledRejection', onUnhandled);
    mock.restore();
  }
});
