import {flightAPI} from './flight-api.js';
import {play, stop} from './player.js';
import {radioDirectory, saveRadioChoice, stationArtwork} from './radio-directory.js';
import {$, esc, radioTrack, state} from './state.js';

const days = ['Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun'];
const limit = 6;
let closeEditor;

export function stopFlightEditor() {
  closeEditor?.();
  closeEditor = undefined;
}

function localInput(date) {
  return new Date(+date - date.getTimezoneOffset() * 60000).toISOString().slice(0, 16);
}

export function openFlightEditor(schedule, recordNow, onSaved) {
  stopFlightEditor();
  const zone = Intl.DateTimeFormat().resolvedOptions().timeZone;
  const recurring = !!schedule && schedule.recurrence.kind !== 'once';
  const start = schedule ? new Date(schedule.nextStartsAt) : new Date(Date.now() + 120000);
  const end = schedule ? new Date(schedule.nextEndsAt) : new Date(+start + 4 * 3600000);
  const startValue = localInput(start);
  const startClock = recurring ? schedule.recurrence.localStart : startValue.slice(11);
  const endClock = recurring ? schedule.recurrence.localEnd : localInput(end).slice(11);
  let stations = state.flight.stations;
  const lineup = [...(schedule?.stationSnapshots || [])];
  const supplied = new Map();
  let directoryRows = [], resultsRequest, nextCursor, previewURL;
  const title = schedule ? 'Edit recording' : recordNow ? 'Record now' : 'Schedule recording';
  const checked = schedule ? schedule.nightly : !state.flight.schedules.some(item => item.nightly);
  $('#content').innerHTML = `<div class="recorder-form-heading"><h1>${title}</h1></div>
    <form id="flight-form" class="auth-form flight-editor">
      <label>Recording name<input name="name" value="${esc(schedule?.name || 'Flight recording')}" required maxlength="200"></label>
      ${recordNow ? '<label>Duration (hours)<input name="duration" type="number" value="4" min="0.01" max="12" step="0.01" required></label>' : `
        <div class="flight-time-fields">
          <label>Repeat<select name="repeat"><option value="once">Once</option><option value="daily">Every night</option><option value="weekly">Selected days</option></select></label>
          <label id="flight-start-once">Start date and time<input type="datetime-local" name="start" value="${startValue}" required></label>
          <label id="flight-start-recurring">Start time<input type="time" name="startClock" value="${esc(startClock)}" required></label>
          <label>End time<input type="time" name="end" value="${esc(endClock)}" required></label>
          <label>Time zone<input name="zone" value="${esc(schedule?.timeZone || zone)}" required></label>
        </div>
        <fieldset id="flight-days"><legend>Repeat days</legend>${days.map((day, i) => `<label class="flight-choice"><input type="checkbox" name="day" value="${i + 1}" ${(schedule?.recurrence.weekdays || [1, 2, 3, 4, 5]).includes(i + 1) ? 'checked' : ''}> ${day}</label>`).join('')}</fieldset>
        <label id="flight-nightly" class="flight-choice"><input type="checkbox" name="nightly" ${checked ? 'checked' : ''}> Use this schedule for my Mini’s nightly stash</label>
        <p id="flight-window" aria-live="polite"></p>`}
      <section class="flight-picker" aria-labelledby="lineup-title">
        <div class="section-title"><h2 id="lineup-title">Choose stations</h2><span id="flight-count" aria-live="polite"></span></div>
        <ol id="flight-lineup"></ol>
        <label>Station list<select id="flight-source"><option>Saved presets</option><option>My stations</option><option>SomaFM</option><option>Xiph</option></select></label>
        <div class="flight-search"><label>Find a station<input id="flight-search" type="search" placeholder="Station or genre"></label><button type="button" class="secondary" data-choice="search">Search</button></div>
        <div id="flight-results"></div>
        <details><summary>Add a station by URL</summary>
          <label>Station name<input id="flight-custom-name" maxlength="200"></label>
          <label>Stream URL<input id="flight-custom-url" type="url"></label>
          <button type="button" class="secondary" data-choice="custom">Add station</button>
        </details>
      </section>
      <p id="flight-error" role="alert"></p>
      <div class="hero-actions"><button type="submit" class="primary">${recordNow ? 'Start recording' : 'Save schedule'}</button>
      <button type="button" class="secondary" data-flight="back">Back</button></div>
    </form>`;
  const form = $('#flight-form');
  const fields = form.elements;
  const results = $('#flight-results');
  const line = $('#flight-lineup');
  const source = $('#flight-source');
  const search = $('#flight-search');
  const error = $('#flight-error');
  if (!recordNow) fields.repeat.value = schedule?.recurrence.kind || 'daily';

  closeEditor = () => {
    resultsRequest?.abort();
    if (previewURL && state.current?.url === previewURL) stop();
  };

  function renderLineup() {
    $('#flight-count').textContent = `${lineup.length} of ${limit} stations`;
    line.innerHTML = lineup.map((item, i) => `<li><span>${esc(item.name)}</span><div class="station-actions">
      <button type="button" data-choice="earlier" data-index="${i}" aria-label="Move ${esc(item.name)} up" ${i === 0 ? 'disabled' : ''}>↑</button>
      <button type="button" data-choice="later" data-index="${i}" aria-label="Move ${esc(item.name)} down" ${i === lineup.length - 1 ? 'disabled' : ''}>↓</button>
      <button type="button" data-choice="remove" data-index="${i}" aria-label="Remove ${esc(item.name)}">Remove</button></div></li>`).join('');
  }

  const isDirectory = () => source.value === 'SomaFM' || source.value === 'Xiph';
  function entries() {
    if (isDirectory()) return directoryRows;
    const query = search.value.trim().toLowerCase();
    return stations.filter(s => (source.value !== 'Saved presets' || s.preset) && s.name.toLowerCase().includes(query))
      .map(s => ({...s, url: s.streamURL}));
  }

  function renderResults() {
    const rows = entries();
    results.innerHTML = rows.map((item, i) => {
      const preset = stations.some(s => s.streamURL === item.url && s.preset);
      const added = lineup.some(s => s.streamURL === item.url);
      return `<article class="flight-station">${stationArtwork(item)}<div><strong>${esc(item.name)}</strong>
        ${item.genre ? `<small>${esc(item.genre)}</small>` : ''}</div><div class="station-actions">
        <button type="button" data-choice="preview" data-index="${i}">${previewURL === item.url && state.playing ? 'Stop' : 'Preview'}</button>
        <button type="button" data-choice="preset" data-index="${i}" ${preset ? 'disabled' : ''}>${preset ? 'Saved preset' : 'Save preset'}</button>
        <button type="button" data-choice="add" data-index="${i}" ${added || lineup.length >= limit ? 'disabled' : ''}>${added ? 'Added' : 'Add'}</button>
      </div></article>`;
    }).join('') || '<p class="empty">No matching stations. Try a directory or add a stream URL.</p>';
    if (isDirectory() && nextCursor) results.insertAdjacentHTML('beforeend', '<button type="button" class="secondary" data-choice="more">Show more stations</button>');
  }

  async function searchDirectory(more = false) {
    resultsRequest?.abort();
    if (!isDirectory()) {
      renderResults();
      return;
    }
    const request = resultsRequest = new AbortController();
    if (!more) {
      nextCursor = '';
      directoryRows = [];
      results.textContent = 'Finding stations…';
    }
    try {
      const page = await radioDirectory(source.value, search.value.trim(), request.signal, more ? nextCursor : '');
      if (request.signal.aborted || !form.isConnected) return;
      directoryRows = [...directoryRows, ...page.data];
      nextCursor = page.nextCursor;
      renderResults();
    } catch (problem) {
      if (problem.name !== 'AbortError' && form.isConnected) results.textContent = problem.message;
    }
  }

  function chosenWindow() {
    const start = new Date(fields.start.value);
    const end = new Date(fields.start.value.slice(0, 10) + 'T' + fields.end.value);
    if (end < start) end.setDate(end.getDate() + 1);
    if (!(end > start)) throw new Error('Choose distinct start and end times.');
    return [start, end];
  }

  function renderWindow() {
    if (recordNow) return;
    const repeat = fields.repeat.value;
    fields.zone.disabled = repeat === 'once';
    $('#flight-start-once').hidden = fields.start.disabled = repeat !== 'once';
    $('#flight-start-recurring').hidden = fields.startClock.disabled = repeat === 'once';
    $('#flight-days').hidden = repeat !== 'weekly';
    $('#flight-nightly').hidden = repeat === 'once';
    if (repeat === 'once') {
      try {
        const [start, end] = chosenWindow();
        $('#flight-window').textContent = `${start.toLocaleString()} – ${end.toLocaleString()} · ${(end - start) / 3600000} hours · ${lineup.length} stations`;
      } catch (problem) {
        $('#flight-window').textContent = problem.message;
      }
    } else {
      const selected = new FormData(form).getAll('day').map(i => days[Number(i) - 1]);
      const when = repeat === 'daily' ? 'Every night' : selected.join(', ') || 'Choose repeat days';
      $('#flight-window').textContent = `${when} · ${fields.startClock.value}–${fields.end.value} · ${fields.zone.value} · ${lineup.length} stations`;
    }
  }

  function renderChoices() {
    renderLineup();
    renderResults();
    renderWindow();
  }

  function add(item) {
    if (lineup.length >= limit) throw new Error('Remove a station before adding another.');
    if (lineup.some(station => station.streamURL === item.url)) return;
    const saved = stations.find(station => station.streamURL === item.url);
    if (!saved) supplied.set(item.url, item);
    lineup.push(saved || {name: item.name, streamURL: item.url});
  }

  form.addEventListener('input', () => {
    renderWindow();
    if (document.activeElement === search && !isDirectory()) renderResults();
  });
  source.addEventListener('change', () => {
    search.value = '';
    searchDirectory();
  });
  search.addEventListener('keydown', event => {
    if (event.key === 'Enter') {
      event.preventDefault();
      searchDirectory();
    }
  });
  form.addEventListener('click', async event => {
    const button = event.target.closest('[data-choice]');
    if (!button) return;
    const {choice, index} = button.dataset;
    const row = Number(index), item = entries()[row];
    error.textContent = '';
    try {
      if (choice === 'search' || choice === 'more') {
        await searchDirectory(choice === 'more');
        return;
      }
      if (choice === 'preview') {
        if (previewURL === item.url && state.playing) stop();
        else {
          previewURL = item.url;
          await play(radioTrack(item), true, false);
        }
      }
      if (choice === 'preset') {
        button.disabled = true;
        const saved = await saveRadioChoice(item, true);
        stations = [...stations.filter(s => s.id !== saved.id), saved];
      }
      if (choice === 'add') add(item);
      if (choice === 'custom') {
        const name = $('#flight-custom-name').value.trim();
        let url;
        try { url = new URL($('#flight-custom-url').value); } catch {}
        if (!name || !url || !['http:', 'https:'].includes(url.protocol) || url.username || url.password) {
          throw new Error('Enter a station name and an HTTP or HTTPS stream URL.');
        }
        add({name, url: url.href});
        $('#flight-custom-name').value = $('#flight-custom-url').value = '';
      }
      if (choice === 'remove') lineup.splice(row, 1);
      if (choice === 'earlier' || choice === 'later') {
        const next = row + (choice === 'earlier' ? -1 : 1);
        [lineup[row], lineup[next]] = [lineup[next], lineup[row]];
      }
      if (!form.isConnected) return;
      renderChoices();
      if (choice === 'earlier' || choice === 'later') {
        const reordered = row + (choice === 'earlier' ? -1 : 1);
        line.querySelector(`[data-choice="${choice}"][data-index="${reordered}"]:not(:disabled)`)?.focus();
        if (!line.contains(document.activeElement)) line.children[reordered]?.querySelector('button:not(:disabled)')?.focus();
      } else if (choice === 'remove') {
        (line.children[Math.min(row, lineup.length - 1)]?.querySelector('[data-choice=remove]') || source).focus();
      }
    } catch (problem) {
      error.textContent = problem.message;
      button.disabled = false;
    }
  });

  form.addEventListener('submit', async event => {
    event.preventDefault();
    const submit = event.submitter;
    const data = new FormData(form);
    const name = data.get('name').trim();
    submit.disabled = true;
    error.textContent = '';
    try {
      if (!lineup.length) throw new Error('Choose at least one station.');
      const body = {name, stationIds: []};
      if (recordNow) body.durationMs = Math.round(Number(data.get('duration')) * 3600000);
      else {
        const kind = data.get('repeat');
        const rule = {kind};
        if (kind !== 'once') Object.assign(rule, {
          localStart: data.get('startClock'), localEnd: data.get('end'),
          weekdays: data.getAll('day').map(Number), endDate: schedule?.recurrence.endDate ?? null,
        });
        const [onceStart, onceEnd] = kind === 'once' ? chosenWindow() : [null, null];
        Object.assign(body, {startsAt: onceStart?.toISOString(), endsAt: onceEnd?.toISOString(), timeZone: kind === 'once' ? zone : data.get('zone'), recurrence: rule, nightly: kind !== 'once' && fields.nightly.checked});
      }
      for (const item of [...lineup]) {
        const station = item.id ? item : await saveRadioChoice(supplied.get(item.streamURL), false);
        item.id = station.id;
        body.stationIds.push(station.id);
      }
      if (!form.isConnected) return;
      if (recordNow) await flightAPI('flight-recorder/sessions', 'POST', body);
      else await flightAPI('flight-recorder/schedules' + (schedule ? '/' + schedule.id : ''), schedule ? 'PATCH' : 'POST', body, schedule?.version);
      if (form.isConnected) await onSaved();
    } catch (problem) {
      error.textContent = problem.message;
    } finally {
      submit.disabled = false;
    }
  });
  renderChoices();
}
