import assert from 'node:assert/strict';
import { test } from 'node:test';
import { clockNote, dayNote, fromForm, noWake, problem, toForm, when } from '../src/view.js';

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
  assert.equal(noWake(f), true);
  f.wake_cards = ['52:54:00:00:00:01'];
  assert.equal(noWake(f), false);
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

test('a day says what it does', () => {
  const f = toForm({ days: { mon: { off: '00:30', wake: '07:00' } } });
  assert.equal(dayNote(f, 0), 'Off at 00:30, early on Monday. Wakes Monday at 07:00 if it is off.');
  assert.equal(dayNote(f, 1), 'Not switched off on Tuesday.');
});

test("times are shown as the server's clock has them", () => {
  assert.equal(when('2026-12-29T23:00:00+02:00'), 'Tue 29 Dec 23:00');
  assert.equal(when(''), '');
  assert.match(clockNote(7200), /2 h ahead/);
  assert.match(clockNote(3), /agrees/);
});
