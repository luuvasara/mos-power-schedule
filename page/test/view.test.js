import assert from 'node:assert/strict';
import { test } from 'node:test';
import { clockNote, dayNote, fromForm, problem, stuck, toForm, wakeAfter, when } from '../src/view.js';

test('everything is off and no reason is switched off at first', () => {
  const f = toForm({});
  assert.equal(f.enabled, false);
  assert.ok(Object.values(f.reasons).every(Boolean));
  assert.equal(problem(f), '');
});

test('an enabled schedule needs a time to switch off, and a wake time or no clock wake', () => {
  const f = toForm({ enabled: true });
  assert.match(problem(f), /at least one day/);
  f.days.mon.off = '23:00';
  assert.match(problem(f), /no day has a wake time/);
  f.wake_clock = false;
  assert.equal(problem(f), '');
  assert.match(stuck(f, []), /presses its button/);
  f.wake_cards = ['52:54:00:00:00:01'];
  assert.match(stuck(f, [{ mac: '52:54:00:00:00:01', supports: false }]), /no network card can wake/);
  assert.match(stuck(f, [{ mac: '52:54:00:00:00:01', supports: true }]), /over the network/);
});

test('wrong times and numbers are refused', () => {
  for (const [change, why] of [
    [(f) => { f.days.tue.off = '24:00'; }, /23:00/],
    [(f) => { f.warn_minutes = 61; }, /warning/],
    [(f) => { f.wait_minutes = ''; }, /longest wait/],
    [(f) => { f.wait_minutes = 1.5; }, /longest wait/],
  ]) {
    const f = toForm({});
    change(f);
    assert.match(problem(f), why);
  }
});

test('numbers are saved as numbers and unknown keys are kept', () => {
  const f = toForm({});
  f.warn_minutes = '5';
  const s = fromForm(f, { later: 1 });
  assert.equal(s.warn_minutes, 5);
  assert.equal(s.later, 1);
});

test('a day says when the server comes back', () => {
  const f = toForm({ enabled: true, days: { mon: { off: '23:00', wake: '07:00' }, fri: { off: '0:30' } } });
  assert.equal(dayNote(f, 0), 'Off Monday at 23:00, wakes Monday at 07:00, 7 days later.');
  assert.equal(dayNote(f, 1), 'Not switched off on Tuesday.');
  assert.equal(dayNote(f, 4), 'Off at 00:30, early on Friday, wakes Monday at 07:00, 3 days later.');
  assert.deepEqual(wakeAfter(toForm({ days: { mon: { off: '01:00', wake: '07:00' } } }), 0), { name: 'Monday', wake: '07:00', later: 0 });
  assert.equal(stuck(f, []), '');
});

test('times are 24-hour HH:MM, and one digit of hour is filled up', () => {
  const f = toForm({ days: { mon: { off: '7:05' } } });
  assert.equal(problem(f), '');
  assert.equal(fromForm(f).days.mon.off, '07:05');
  for (const wrong of ['11:00 PM', '24:00', '7', '12:60']) {
    f.days.mon.off = wrong;
    assert.match(problem(f), /24-hour/, wrong);
  }
});

test("times are shown as the server's clock has them", () => {
  assert.equal(when('2026-12-29T23:00:00+02:00'), 'Tue 29 Dec 23:00');
  assert.equal(when(''), '');
  assert.match(clockNote(7200), /2 h ahead/);
  assert.match(clockNote(3), /agrees/);
});

test('a wake less than five minutes after switching off is not the one that follows', () => {
  const one = (off, wake) => toForm({ days: { mon: { off, wake } } });
  assert.deepEqual(wakeAfter(one('23:00', '23:05'), 0), { name: 'Monday', wake: '23:05', later: 0 });
  assert.deepEqual(wakeAfter(one('23:00', '23:04'), 0), { name: 'Monday', wake: '23:04', later: 7 });
  const night = toForm({ days: { mon: { off: '23:58' }, tue: { wake: '00:01' } } });
  assert.equal(wakeAfter(night, 0).later, 1 + 7);
});
