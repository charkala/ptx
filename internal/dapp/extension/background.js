// Holds wallet state set by peth and performs read-only RPC calls for pages,
// so a page's CSP or CORS policy cannot block them.
const READ_METHODS = new Set([
  'eth_blockNumber', 'eth_call', 'eth_estimateGas', 'eth_feeHistory', 'eth_gasPrice',
  'eth_getBalance', 'eth_getBlockByHash', 'eth_getBlockByNumber', 'eth_getCode',
  'eth_getLogs', 'eth_getStorageAt', 'eth_getTransactionByHash', 'eth_getTransactionCount',
  'eth_getTransactionReceipt', 'eth_maxPriorityFeePerGas', 'eth_syncing', 'net_version',
  'web3_clientVersion',
]);

chrome.runtime.onMessage.addListener((msg, _sender, reply) => {
  if (msg.type === 'getState') {
    chrome.storage.session.get('state').then((v) => reply(v.state || null));
    return true;
  }
  if (msg.type === 'setState') {
    chrome.storage.session.set({ state: msg.state }).then(() => reply(true));
    return true;
  }
  if (msg.type === 'rpc') {
    rpc(msg.method, msg.params).then(reply, (e) => reply({ error: { code: -32603, message: String(e.message || e) } }));
    return true;
  }
});

async function rpc(method, params) {
  if (!READ_METHODS.has(method)) {
    return { error: { code: 4200, message: 'peth: unsupported method ' + method } };
  }
  const { state } = await chrome.storage.session.get('state');
  if (!state || !state.rpcUrl) return { error: { code: 4900, message: 'peth: no chain set' } };
  const res = await fetch(state.rpcUrl, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ jsonrpc: '2.0', id: 1, method, params: params || [] }),
  });
  return res.json();
}
