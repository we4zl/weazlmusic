import {api, flushState} from './api.js';
import {flightAPI, flightIdentity} from './flight-api.js';
import {esc, state} from './state.js';

export async function radioDirectory(source, query, signal, cursor) {
  const params = new URLSearchParams({
    provider: source === 'SomaFM' ? 'somafm' : 'icecast', query, limit: 48, ...(cursor ? {cursor} : {}),
  });
  return flightAPI('radio/directory?' + params, 'GET', undefined, undefined, signal);
}

export function stationArtwork(station) {
  return station.image
    ? `<img class="station-art" src="${esc(station.image)}" alt="" width="36" height="36" loading="lazy">`
    : `<span class="station-art" aria-hidden="true">${esc(Array.from(station.name)[0] || '♪')}</span>`;
}

export async function saveRadioChoice(entry, preset) {
  const identity = flightIdentity();
  await flushState();
  const {data: stations} = await flightAPI('radio/stations');
  let saved = stations.find(station => station.streamURL === entry.url);
  if (!saved) {
    ({data: saved} = await flightAPI('radio/stations', 'POST', {
      name: entry.name, streamURL: entry.url, preset,
    }));
  } else if (preset && !saved.preset) {
    ({data: saved} = await flightAPI('radio/stations/' + encodeURIComponent(saved.id), 'PATCH', {preset}, saved.version));
  }
  const settings = await api('state');
  if (identity === flightIdentity()) {
    state.stationsVersion = settings.stationsVersion;
    state.stations = settings.stations;
  }
  return saved;
}
