<template>
  <v-container class="pa-0">
    <v-alert v-if="error || statusError" type="error" variant="tonal" class="mb-4"><span class="text-high-emphasis">{{ error || statusError }}</span></v-alert>
    <v-alert v-if="loadError" type="error" variant="tonal" class="mb-4">
      <span class="text-high-emphasis">{{ loadError }}</span>
      <div v-if="damaged" class="mt-2">
        <div class="text-high-emphasis">The file is damaged, ex. by a power cut while it was written, and nothing is switched off meanwhile. You can replace it: the schedule starts switched off.</div>
        <v-btn size="small" variant="outlined" class="mt-2" @click="startAgain">Start again with empty settings</v-btn>
      </div>
    </v-alert>
    <v-alert v-if="status.message" type="warning" variant="tonal" class="mb-4"><span class="text-high-emphasis">{{ status.message }}</span></v-alert>

    <v-card class="mb-4">
      <v-card-title class="text-wrap">
        Power schedule
        <Help text="Switches the server off with MOS's ordinary shutdown, never by cutting power, and wakes it by its clock or over the network. No suspend or sleep. Nothing happens until you switch the schedule on and save." />
      </v-card-title>
      <v-card-text v-if="loaded" class="text-break">
        <div v-if="!status.next?.off">No switch-off is planned.</div>
        <template v-else>
          <div>
            <strong>Next off:</strong> {{ when(status.next.off) }}
            <v-chip v-if="status.next.skipped" size="small" color="info" variant="tonal" class="ml-1"><span class="text-high-emphasis">skipped</span></v-chip>
            <v-chip v-else-if="status.next.waiting_until" size="small" color="warning" variant="tonal" class="ml-1"><span class="text-high-emphasis">waiting</span></v-chip>
          </div>
          <div><strong>Then wakes:</strong> {{ when(status.next.wake) || 'not by itself' }}</div>
          <div v-if="status.next.waiting_until && !status.next.skipped">It waits until {{ when(status.next.waiting_until) }} at the latest, then leaves the server on.</div>
          <div class="d-flex flex-wrap align-center ga-2 mt-2">
            <v-btn v-if="!status.next.skipped" size="small" variant="tonal" :loading="busy === 'skip'" @click="act('skip')">Not tonight</v-btn>
            <v-btn v-else size="small" variant="tonal" :loading="busy === 'unskip'" @click="act('unskip')">Switch off after all</v-btn>
            <Help text="Leaves the server on for the next planned switch-off only, also if you then move its time by a few hours. The one after that happens as usual." />
          </div>
        </template>
        <div v-if="status.holding?.length" class="mt-3">
          <strong>What would keep it on right now:</strong>
          <ul class="pl-5">
            <li v-for="h in status.holding" :key="h.text">{{ h.text }}</li>
          </ul>
        </div>
        <div v-if="status.last?.off" class="mt-3">
          <strong>Last time:</strong> went off {{ when(status.last.off) }},
          {{ status.last.woke ? `started ${when(status.last.woke)}` : 'not started since' }},
          {{ status.last.planned ? `wake was planned for ${when(status.last.planned)}` : 'no wake was planned' }}.
        </div>
        <div class="text-caption text-medium-emphasis mt-3">Server time {{ when(status.now) }} ({{ status.zone }}). Times below are in this zone and follow daylight saving.</div>
      </v-card-text>
    </v-card>

    <template v-if="form">
      <v-card class="mb-4">
        <v-card-title class="text-wrap">When</v-card-title>
        <v-card-text>
          <Field label="Switch off on a schedule" note="Off after installation. ex. on, with 23:00 and 07:00, for a film server used in the evening.">
            <v-switch v-model="form.enabled" color="primary" aria-label="Switch off on a schedule" hide-details density="compact" />
          </Field>
          <v-alert v-if="stuck(form, status.cards)" type="warning" variant="tonal" density="compact" class="my-2" role="status"><span class="text-high-emphasis">{{ stuck(form, status.cards) }}</span></v-alert>
          <div class="text-caption text-medium-emphasis mt-2">Times are on the 24-hour clock, ex. 23:00. Empty: nothing happens. “Off” is when that day ends for the server, “Wake” when it starts. A wake less than 5 minutes after “Off” counts for a later day.</div>
          <Field v-for="([id, name], i) in days" :key="id" :label="name" :note="dayNote(form, i)">
            <div class="times">
              <v-text-field v-model.trim="form.days[id].off" :label="`Off on ${name}`" placeholder="ex. 23:00" maxlength="5" inputmode="numeric" :error-messages="timeProblem(form.days[id].off)" density="compact" hide-details="auto" persistent-placeholder />
              <v-text-field v-model.trim="form.days[id].wake" :label="`Wake on ${name}`" placeholder="ex. 07:00" maxlength="5" inputmode="numeric" :error-messages="timeProblem(form.days[id].wake)" density="compact" hide-details="auto" persistent-placeholder />
            </div>
          </Field>
          <div class="my-2">
            <v-btn size="small" variant="tonal" @click="copyMonday">Use Monday's times every day</v-btn>
          </div>
          <Field label="Warn minutes before" note="A MOS notification, so that you can press Not tonight. 0 to 60; ex. 10. 0 sends none.">
            <v-text-field v-model="form.warn_minutes" type="number" min="0" max="60" aria-label="Warn minutes before" density="compact" hide-details />
          </Field>
          <Field label="Longest wait, minutes" note="If something below is still going on, it waits this long and then leaves the server on until the next night. 0 to 720; ex. 120. With 0, anything going on at the time means the server stays on that night.">
            <v-text-field v-model="form.wait_minutes" type="number" min="0" max="720" aria-label="Longest wait, minutes" density="compact" hide-details />
          </Field>
        </v-card-text>
      </v-card>

      <v-card class="mb-4">
        <v-card-title class="text-wrap">Waking again</v-card-title>
        <v-card-text class="text-break">
          <Field label="Wake by clock" note="Sets the alarm of the hardware clock and reads it back before switching off. If the system does not take it, the server stays on. Switch this off if you only wake over the network.">
            <v-switch v-model="form.wake_clock" color="primary" aria-label="Wake by clock" hide-details density="compact" />
          </Field>
          <Field label="Try the wake alarm" note="Sets the alarm for the next wake time, reads it back and puts the old value back. It does not switch off, and cannot tell whether the BIOS will start the machine.">
            <div>
              <v-btn size="small" variant="tonal" :loading="busy === 'test'" :disabled="!status.clock?.present" @click="act('test')">Try the alarm</v-btn>
              <div v-if="tried" class="mt-2" role="status">{{ tried }}</div>
            </div>
          </Field>
          <div class="text-caption text-medium-emphasis mt-2 mb-3">
            {{ status.clock?.present ? clockNote(status.clock.offset) : loaded ? 'No hardware clock that can wake this machine was found.' : '' }}
            <span v-if="status.clock?.wakeup === 'disabled'">The system says the clock may not wake the machine.</span>
          </div>
          <Field v-for="c in status.cards" :key="c.mac" :label="`Wake over the network: ${c.name}`" :note="cardNote(c)">
            <v-switch :model-value="form.wake_cards.includes(c.mac)" color="primary" :aria-label="`Wake over the network: ${c.name}`" :disabled="!c.supports && !form.wake_cards.includes(c.mac)" hide-details density="compact" @update:model-value="card(c.mac, $event)" />
          </Field>
          <div v-if="loaded && !status.cards?.length">No network card was found.</div>
          <h3 class="text-subtitle-1 mt-4">What the BIOS must allow</h3>
          <ul class="pl-5">
            <li>Wake by clock: a setting such as “Resume by RTC alarm” or “Power on by alarm”, left to the operating system.</li>
            <li>Wake over the network: “Wake on LAN” or “Power on by PCIe”.</li>
            <li>“ErP” or “Deep sleep” off: they cut the standby power that both need.</li>
          </ul>
          <div class="mt-1 text-medium-emphasis">Try it once while you are near the machine: set a wake time a few minutes after a switch-off.</div>
        </v-card-text>
      </v-card>

      <v-card class="mb-4">
        <v-card-title class="text-wrap">Wait while</v-card-title>
        <v-card-text>
          <Field v-for="[id, name, why] in reasons" :key="id" :label="name" :note="why">
            <v-switch v-model="form.reasons[id]" color="primary" :aria-label="`Wait while: ${name}`" hide-details density="compact" />
          </Field>
          <Field label="These containers run" note="Docker containers that keep the server on while they run, ex. one that does a nightly backup. None by default.">
            <v-select v-model="form.containers" :items="containerChoices" aria-label="Containers that keep the server on" multiple chips density="compact" hide-details no-data-text="No containers found" />
          </Field>
        </v-card-text>
      </v-card>

      <div class="d-flex flex-wrap align-center ga-3 mb-4">
        <v-btn color="primary" :loading="saving" :disabled="(!edited && !unapplied) || !!invalid" @click="save">Save and apply</v-btn>
        <v-btn v-if="edited" variant="text" @click="discard">Discard changes</v-btn>
        <span v-if="invalid" class="text-error" role="alert">{{ invalid }}</span>
        <span v-else-if="edited" class="text-medium-emphasis">Changes are not saved yet.</span>
        <span v-else-if="unapplied" class="text-medium-emphasis">Press Save and apply to finish.</span>
      </div>
    </template>

    <v-card v-if="status.events?.length">
      <v-card-title class="text-wrap">What happened</v-card-title>
      <v-card-text class="text-break">
        <div v-for="(e, i) in status.events" :key="i">{{ when(e.at) }}: {{ e.text }}</div>
      </v-card-text>
    </v-card>
  </v-container>
</template>

<script setup>
import { computed, onMounted, onUnmounted, ref } from 'vue';
import { getSettings, power, saveSettings } from './api.js';
import Field from './Field.vue';
import Help from './Help.vue';
import { clockNote, dayNote, days, fromForm, problem, reasons, stuck, timeProblem, toForm, when } from './view.js';

const status = ref({});
const settings = ref(null); // null until read: nothing can be saved over unread settings
const form = ref(null);
const loaded = ref(false);
const saving = ref(false);
const busy = ref('');
const tried = ref('');
const error = ref(''); // of saving and of the buttons
const statusError = ref(''); // of the refresh, gone when one works again
const loadError = ref('');
const damaged = ref(false);
const unapplied = ref(false); // to be saved again although the form shows no change
let timer;
let gone = false;
let asked = 0;

const edited = computed(() => !!form.value && JSON.stringify(form.value) !== JSON.stringify(toForm(settings.value)));
const invalid = computed(() => (form.value ? problem(form.value) : ''));
// A chosen container that is gone stays in the list, so that it can be taken out.
const containerChoices = computed(() => [...new Set([...(status.value.containers || []), ...(form.value?.containers || [])])]);

function cardNote(c) {
  if (c.problem) return `${c.mac}. ${c.problem}`;
  if (!c.supports) return `${c.mac}. This card does not say it can be woken by a magic packet.`;
  return `${c.mac}. Now ${c.on ? 'on' : 'off'} in the card. Another computer on the same network wakes it by sending a magic packet to this address. Set again at every start.`;
}

function card(mac, on) {
  const rest = form.value.wake_cards.filter((x) => x !== mac);
  form.value.wake_cards = on ? [...rest, mac] : rest;
}

function copyMonday() {
  for (const [id] of days.slice(1)) form.value.days[id] = { ...form.value.days.mon };
}

const discard = () => { form.value = toForm(settings.value); };

async function refresh() {
  const n = ++asked;
  try {
    const s = await power('status');
    if (n !== asked) return; // a newer answer is on its way
    status.value = s;
    loaded.value = true;
    statusError.value = '';
  } catch (e) {
    if (n === asked) statusError.value = e.message;
  }
}

async function load() {
  try {
    settings.value = (await getSettings()) || {};
  } catch (e) {
    if (!/Settings not found/.test(e.message)) {
      damaged.value = /Error reading settings/.test(e.message);
      loadError.value = `The settings could not be read, so they cannot be changed here: ${e.message}`;
      return;
    }
    settings.value = {};
  }
  damaged.value = false;
  loadError.value = '';
  discard();
}

// Replaces a damaged file, at the next Save.
function startAgain() {
  settings.value = {};
  discard();
  unapplied.value = true;
  damaged.value = false;
  loadError.value = '';
}

async function save() {
  saving.value = true;
  try {
    // A copy of its own, so that what is typed during the save is not taken as saved.
    const typed = JSON.stringify(form.value);
    const next = JSON.parse(JSON.stringify(fromForm(form.value, settings.value)));
    await saveSettings(next);
    settings.value = next;
    if (JSON.stringify(form.value) === typed) discard();
    unapplied.value = true;
    await power('apply');
    unapplied.value = false;
    error.value = '';
  } catch (e) {
    error.value = unapplied.value
      ? `The settings were saved, but could not be put to use: ${e.message} Press Save and apply to try again.`
      : e.message;
  }
  saving.value = false;
  await refresh();
}

async function act(what) {
  busy.value = what;
  if (what === 'test') tried.value = '';
  try {
    const r = await power(what);
    if (what === 'test') tried.value = r.text;
    error.value = '';
  } catch (e) {
    error.value = e.message;
    if (what === 'test') tried.value = e.message;
  }
  busy.value = '';
  await refresh();
}

async function poll() {
  if (!document.hidden) {
    // A read that was refused is tried again; a damaged file waits for the user.
    if (!form.value && !damaged.value) await load();
    await refresh();
  }
  if (!gone) timer = setTimeout(poll, 15000);
}

onMounted(async () => {
  await load();
  await poll();
});
onUnmounted(() => {
  gone = true;
  clearTimeout(timer);
});
</script>

<style scoped>
.times {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 8px;
}
</style>
