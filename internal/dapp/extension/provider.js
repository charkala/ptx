// peth EIP-1193 provider. Runs in the page (MAIN world) at document_start.
// Keys never enter the page: requests that need a key wait in a queue that
// the peth CLI reads and answers through window.__peth (via Pinchtab eval).
(() => {
  if (window.__peth) return;

  // Methods peth must answer. Everything else is read-only RPC.
  const WALLET_METHODS = new Set([
    'personal_sign', 'eth_signTypedData_v4', 'eth_sendTransaction',
    'wallet_switchEthereumChain', 'wallet_addEthereumChain',
  ]);

  let state = null;
  let requested = false; // the page called eth_requestAccounts
  let markReady;
  const ready = new Promise((r) => { markReady = r; });
  const listeners = {};
  const pending = new Map(); // id -> {method, params, resolve, reject}
  const rpcCalls = new Map();
  let nextId = 1;

  const emit = (event, data) => (listeners[event] || []).slice().forEach((f) => { try { f(data); } catch (_) {} });
  const rpcError = (code, message) => Object.assign(new Error(message), { code });
  const post = (data) => window.postMessage({ peth: 'page', ...data }, '*');

  function applyState(next) {
    if (!next) return;
    const prev = state;
    state = { ...next, chainId: '0x' + BigInt(next.chainId).toString(16) };
    if (!prev) {
      markReady();
      emit('connect', { chainId: state.chainId });
    }
    if (prev && prev.chainId !== state.chainId) emit('chainChanged', state.chainId);
    if (!prev || prev.address !== state.address) emit('accountsChanged', accounts());
    provider.chainId = state.chainId;
    provider.networkVersion = String(parseInt(state.chainId, 16));
    provider.selectedAddress = state.address || null;
  }

  const accounts = () => (state && state.address ? [state.address.toLowerCase()] : []);

  window.addEventListener('message', (e) => {
    const m = e.data;
    if (e.source !== window || !m || m.peth !== 'ext') return;
    if (m.type === 'state') applyState(m.state);
    if (m.type === 'rpc' && rpcCalls.has(m.id)) {
      const { resolve, reject } = rpcCalls.get(m.id);
      rpcCalls.delete(m.id);
      if (m.res && m.res.error) reject(rpcError(m.res.error.code, m.res.error.message));
      else resolve(m.res ? m.res.result : null);
    }
  });

  async function request({ method, params } = {}) {
    if (typeof method !== 'string') throw rpcError(-32600, 'invalid request');
    switch (method) {
      case 'eth_chainId':
        await ready;
        return state.chainId;
      case 'net_version':
        await ready;
        return String(parseInt(state.chainId, 16));
      case 'eth_accounts':
        await ready;
        return accounts();
      case 'eth_requestAccounts':
        requested = true;
        await ready;
        if (!state.address) throw rpcError(4100, 'peth: no active wallet');
        return accounts();
      case 'wallet_requestPermissions':
      case 'wallet_getPermissions':
        return [{ parentCapability: 'eth_accounts' }];
      case 'eth_sign':
        throw rpcError(4200, 'peth: eth_sign is not supported');
    }
    if (WALLET_METHODS.has(method)) {
      await ready;
      return new Promise((resolve, reject) => {
        pending.set(nextId++, { method, params: params || [], resolve, reject });
      });
    }
    await ready;
    return new Promise((resolve, reject) => {
      const id = nextId++;
      rpcCalls.set(id, { resolve, reject });
      post({ type: 'rpc', id, method, params: params || [] });
    });
  }

  const provider = {
    isPeth: true,
    // ponytail: claims MetaMask so dApps that only offer a MetaMask button still connect.
    isMetaMask: true,
    chainId: null,
    networkVersion: null,
    selectedAddress: null,
    request,
    isConnected: () => state !== null,
    enable: () => request({ method: 'eth_requestAccounts' }),
    send(methodOrPayload, paramsOrCb) {
      if (typeof methodOrPayload === 'string') return request({ method: methodOrPayload, params: paramsOrCb });
      return this.sendAsync(methodOrPayload, paramsOrCb);
    },
    sendAsync(payload, cb) {
      request(payload).then(
        (result) => cb(null, { id: payload.id, jsonrpc: '2.0', result }),
        (error) => cb(error, { id: payload.id, jsonrpc: '2.0', error }),
      );
    },
    on(event, f) { (listeners[event] = listeners[event] || []).push(f); return provider; },
    once(event, f) {
      const g = (d) => { provider.removeListener(event, g); f(d); };
      return provider.on(event, g);
    },
    removeListener(event, f) {
      listeners[event] = (listeners[event] || []).filter((x) => x !== f);
      return provider;
    },
    removeAllListeners(event) {
      if (event) delete listeners[event];
      else Object.keys(listeners).forEach((k) => delete listeners[k]);
      return provider;
    },
  };
  provider.off = provider.removeListener;
  provider.addListener = provider.on;

  // Control surface for the peth CLI. Results are strings so Pinchtab eval
  // returns them unchanged.
  window.__peth = {
    setState(s) {
      applyState(s);
      post({ type: 'setState', state: s });
      return 'ok';
    },
    state: () => JSON.stringify(state),
    requested: () => requested,
    pending: () => JSON.stringify([...pending].map(([id, r]) => ({ id, method: r.method, params: r.params, origin: location.origin }))),
    resolve(id, result) {
      const r = pending.get(id);
      if (!r) return 'missing';
      pending.delete(id);
      r.resolve(result);
      return 'ok';
    },
    reject(id, code, message) {
      const r = pending.get(id);
      if (!r) return 'missing';
      pending.delete(id);
      r.reject(rpcError(code, message));
      return 'ok';
    },
  };

  try {
    Object.defineProperty(window, 'ethereum', { value: provider, configurable: true, writable: true });
  } catch (_) {}

  // EIP-6963 discovery.
  const info = Object.freeze({
    uuid: crypto.randomUUID(),
    name: 'peth',
    rdns: 'io.github.charkala.peth',
    icon: 'data:image/svg+xml;base64,' + btoa('<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><rect width="32" height="32" rx="6" fill="#222"/><text x="16" y="22" font-size="16" text-anchor="middle" fill="#fff">p</text></svg>'),
  });
  const announce = () => window.dispatchEvent(new CustomEvent('eip6963:announceProvider', { detail: Object.freeze({ info, provider }) }));
  window.addEventListener('eip6963:requestProvider', announce);
  announce();

  post({ type: 'hello' });
})();
