// What the page says, apart from how it looks.
export const days = [
  ['mon', 'Monday'], ['tue', 'Tuesday'], ['wed', 'Wednesday'], ['thu', 'Thursday'],
  ['fri', 'Friday'], ['sat', 'Saturday'], ['sun', 'Sunday'],
];

// The reasons to wait, in the order shown. The program knows the same ids.
export const reasons = [
  ['vm', 'A running virtual machine', 'On a shutdown MOS does not shut virtual machines down first, so the guest loses power, ex. a Windows VM in the middle of an update.'],
  ['parity', 'Parity build or check', 'A stopped build leaves the array without protection, a stopped check starts from the beginning, ex. 14 hours on a large disk.'],
  ['pool', 'Pool scrub, resilver or balance', 'ex. a Btrfs balance or a ZFS resilver after a disk was replaced.'],
  ['snapraid', 'SnapRAID running', 'ex. the nightly sync of a mergerfs pool.'],
  ['files', 'File copy, move or backup', 'Copies and moves started in MOS or with rsync, and a run of the Backup plugin.'],
  ['mover', 'The mover', 'A run of the Mover plugin, ex. from a cache pool to the array.'],
  ['update', 'System or container update', 'An update of MOS, its kernel, drivers, containers or packages that is cut off can leave a system that does not start.'],
  ['ssh', 'Somebody signed in over SSH', 'Includes file transfer by SFTP. An idle terminal that was left open counts too.'],
  ['smb', 'Files open over SMB', 'A file that a computer has open on a share, ex. a film being watched. An open folder does not count.'],
];

const clock = /^([01]?\d|2[0-3]):[0-5]\d$/;
// "7:00" is written "07:00": the program takes two digits.
export const pad = (t) => ((t || '').trim().length === 4 ? `0${t.trim()}` : (t || '').trim());
export const timeProblem = (t) => (!t || clock.test(t.trim()) ? '' : '24-hour time, ex. 23:00');
const whole = (v, low, high) => v !== '' && v !== null && Number.isInteger(Number(v)) && Number(v) >= low && Number(v) <= high;

export function toForm(s = {}) {
  return {
    enabled: !!s.enabled,
    days: Object.fromEntries(days.map(([id]) => [id, { off: s.days?.[id]?.off || '', wake: s.days?.[id]?.wake || '' }])),
    wake_clock: s.wake_clock ?? true,
    wake_cards: [...(s.wake_cards || [])],
    warn_minutes: s.warn_minutes ?? 10,
    wait_minutes: s.wait_minutes ?? 120,
    reasons: Object.fromEntries(reasons.map(([id]) => [id, s.reasons?.[id] ?? true])),
    containers: [...(s.containers || [])],
  };
}

export const fromForm = (f, prev = {}) => ({
  ...prev, ...f, warn_minutes: Number(f.warn_minutes), wait_minutes: Number(f.wait_minutes),
  days: Object.fromEntries(Object.entries(f.days).map(([id, d]) => [id, { off: pad(d.off), wake: pad(d.wake) }])),
});

// Why the form cannot be saved, or "". The program holds the settings to the same rules.
export function problem(f) {
  for (const [id, name] of days) {
    for (const k of ['off', 'wake']) {
      if (timeProblem(f.days[id][k])) return `${name}: a time is written like 23:00 (24-hour clock).`;
    }
  }
  if (!whole(f.warn_minutes, 0, 60)) return 'The warning comes 0 to 60 minutes before.';
  if (!whole(f.wait_minutes, 0, 720)) return 'The longest wait is 0 to 720 minutes.';
  if (!f.enabled) return '';
  if (!days.some(([id]) => f.days[id].off)) return 'Set a time to switch off on at least one day, or switch the schedule off.';
  if (f.wake_clock && !days.some(([id]) => f.days[id].wake)) {
    return 'Wake by clock is on but no day has a wake time. Set one, or switch wake by clock off.';
  }
  return '';
}

// The clock wake that follows switching off on a day, or null. The week goes
// round, so it may be days later.
export function wakeAfter(f, index) {
  if (!f.wake_clock) return null;
  const off = pad(f.days[days[index][0]].off);
  const minutes = (t) => Number(t.slice(0, 2)) * 60 + Number(t.slice(3));
  for (let i = 0; i <= 8; i += 1) {
    const [id, name] = days[(index + i) % 7];
    const wake = pad(f.days[id].wake);
    // The program wakes 5 minutes after switching off at the earliest.
    if (wake && !timeProblem(wake) && i * 1440 + minutes(wake) - minutes(off) >= 5) return { name, wake, later: i };
  }
  return null;
}

// What to say beside the schedule when a switch-off has nothing to end it.
// cards are the machine's, to know which chosen one can wake.
export function stuck(f, cards = []) {
  if (!f.enabled) return '';
  const off = days.findIndex(([id]) => f.days[id].off);
  if (off < 0 || wakeAfter(f, off)) return '';
  const why = f.wake_clock ? 'No day has a wake time' : 'Wake by clock is off';
  return cards.some((c) => c.supports && f.wake_cards.includes(c.mac))
    ? `${why}: after switching off, the server stays off until another computer wakes it over the network or somebody presses its button.`
    : `${why} and no network card can wake it: after switching off, the server stays off until somebody presses its button.`;
}

// What one day's times lead to, in words.
export function dayNote(f, index) {
  const [id, name] = days[index];
  const off = pad(f.days[id].off);
  if (timeProblem(off) || timeProblem(f.days[id].wake)) return 'A time is written like 23:00 (24-hour clock).';
  if (!off) return `Not switched off on ${name}.`;
  const said = off < '12:00' ? `Off at ${off}, early on ${name}` : `Off ${name} at ${off}`;
  const next = wakeAfter(f, index);
  if (!next) return `${said}. No clock wake follows.`;
  const day = next.later === 0 ? 'the same day' : next.name;
  return `${said}, wakes ${day} at ${next.wake}${next.later > 1 ? `, ${next.later} days later` : ''}.`;
}

// "Tue 29 Dec 23:00" as the server's clock shows it, whatever zone the browser is in.
export function when(stamp) {
  const m = /^(\d{4})-(\d\d)-(\d\d)T(\d\d:\d\d)/.exec(stamp || '');
  if (!m) return '';
  const d = new Date(Date.UTC(+m[1], +m[2] - 1, +m[3]));
  const day = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat'][d.getUTCDay()];
  const month = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'][+m[2] - 1];
  return `${day} ${+m[3]} ${month} ${m[4]}`;
}

// How far the hardware clock is from the system's, ex. a clock kept in local time.
export function clockNote(seconds) {
  if (seconds === null || seconds === undefined) return '';
  if (Math.abs(seconds) < 120) return 'The hardware clock agrees with the system clock (UTC).';
  const h = Math.round(Math.abs(seconds) / 36) / 100;
  return `The hardware clock is ${h} h ${seconds > 0 ? 'ahead of' : 'behind'} UTC, ex. because it keeps local time. The alarm is counted from the hardware clock itself, so this is allowed for.`;
}
