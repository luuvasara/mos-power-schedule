// The calls the page makes. All of them are MOS's own API with the signed-in admin's token.
async function call(path, body) {
  const res = await fetch(`/api/v1${path}`, {
    method: body === undefined ? 'GET' : 'POST',
    headers: { Authorization: `Bearer ${localStorage.getItem('authToken')}`, 'Content-Type': 'application/json' },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const data = await res.json();
  if (!res.ok) throw new Error(data.error || res.statusText);
  return data;
}

// Runs a command of mos-power-schedule and returns its JSON answer.
export async function power(...args) {
  const answer = await call('/mos/plugins/query', { command: 'mos-power-schedule', args, timeout: 45, parse_json: true });
  if (answer.timed_out) throw new Error('No answer within 45 seconds.');
  const out = answer.output;
  if (out && typeof out === 'object') {
    if (out.error) throw new Error(out.error);
    return out;
  }
  throw new Error(String(out || 'The program gave no answer.').slice(0, 500));
}

export const getSettings = () => call('/mos/plugins/settings/power-schedule');
export const saveSettings = (settings) => call('/mos/plugins/settings/power-schedule', settings);
