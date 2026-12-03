// Bridges the page's provider (MAIN world) and the background worker.
const send = (data) => window.postMessage({ peth: 'ext', ...data }, '*');
const pushState = () => chrome.runtime.sendMessage({ type: 'getState' }).then((state) => send({ type: 'state', state }));

window.addEventListener('message', async (e) => {
  const m = e.data;
  if (e.source !== window || !m || m.peth !== 'page') return;
  if (m.type === 'hello') return pushState();
  if (m.type === 'setState') {
    await chrome.runtime.sendMessage({ type: 'setState', state: m.state });
    return send({ type: 'state', state: m.state, id: m.id });
  }
  if (m.type === 'rpc') {
    const res = await chrome.runtime.sendMessage({ type: 'rpc', method: m.method, params: m.params });
    send({ type: 'rpc', id: m.id, res });
  }
});
pushState();
