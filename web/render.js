import {refreshPodLibrary} from './pod-library.js';
import {onAirStationURL, podLibraryBookmark} from './player.js';
import {drawPodStatus} from './pod-status.js';
import {stationArtwork} from './radio-directory.js';
import {state, $, esc, duration} from './state.js';
export const head = (label, title, description) => `<div class="page-head"><span class="eyebrow">${esc(label)}</span><h1>${esc(title)}</h1><p>${esc(description)}</p></div>`;
export function cover(item, small = false) {
  return item.coverArt ? `<img class="${small ? 'mini-cover' : 'cover album-art'}" width="400" height="400" src="/api/media/cover?id=${encodeURIComponent(item.coverArt)}" alt="" loading="lazy">` : `<div class="${small ? 'mini-cover' : 'cover'} art-2"><span class="cover-label">We4zlMusic</span>${small ? '' : `<span class="cover-title">${esc(item.title || item.name)}</span>`}</div>`;
}
export const quickButton = label => `<button class="icon-button quick-open" data-quick-open aria-label="Actions for ${esc(label)}" aria-haspopup="menu" aria-expanded="false">⋯</button>`;
export function trackList(items, editable = false) {
  if (!items.length) return '<p class="empty">Nothing here yet. Pick a track and make it yours.</p>';
  return `<div class="recent">${items.map((t,i) => `<div class="track-row" data-quick-kind="track" data-quick-index="${i}"><button data-play="${i}" aria-label="Play ${esc(t.title)}">${cover(t,true)}<span><strong>${esc(t.title)}</strong><small>${esc(t.artist)} · ${esc(t.album)}</small></span></button><span class="length">${duration(t.duration)}</span><button class="icon-button" data-enqueue="${i}" aria-label="Queue ${esc(t.title)}">+</button><button class="icon-button" data-add-track="${i}" aria-label="Add ${esc(t.title)} to playlist">≡</button>${editable ? `<button class="icon-button" data-playlist-remove="${i}" aria-label="Remove ${esc(t.title)} from playlist">×</button>` : ''}${quickButton(t.title)}</div>`).join('')}</div>`;
}
function albums(shelf = false) {
  return `<div class="album-grid ${shelf ? 'album-shelf' : ''}" ${shelf ? 'id="fresh-shelf" tabindex="0" aria-label="Recently added albums"' : ''}>${state.albums.map((a,i) => `<div class="album-tile" data-quick-kind="album" data-quick-index="${i}"><button class="album-card" data-album="${i}" aria-label="Open ${esc(a.name)}">${cover(a)}<strong>${esc(a.name)}</strong><small>${esc(a.artist)} · ${esc(a.year || '')}</small></button>${quickButton(a.name)}</div>`).join('')}</div>`;
}
function needleButton(withPlayIcon = false) {
  const icon = withPlayIcon ? '<span aria-hidden="true">▶</span> &nbsp;' : '';
  return `<span class="needle-action"><button class="primary" data-action="resume" aria-describedby="needle-hint">${icon}Drop the Needle</button><small id="needle-hint">Random mix</small></span>`;
}
function home() {
  return `<section class="hero"><div class="hero-copy"><p class="eyebrow">GOOD SIGNAL. ZERO SLUDGE.</p><h1>Stay in the flow.</h1><p>Your collection. The underground airwaves.<br>All dialed in. All yours.</p><div class="hero-actions">${needleButton(true)}<button class="secondary" data-view="radio">Find a frequency ↗</button></div></div><img src="appicon.png" alt="We4zlMusic mascot" width="1024" height="1024"></section><section><div class="section-title"><h2>Fresh in the crates</h2><div class="shelf-actions"><button class="icon-button" data-shelf="-1" aria-label="Previous recent albums">←</button><button class="icon-button" data-shelf="1" aria-label="Next recent albums">→</button><button class="text-button" data-view="albums">All albums ↗</button></div></div>${albums(true)}</section><section><div class="section-title"><h2>Your favorites</h2><button class="text-button" data-view="favorites">All favorites ↗</button></div>${trackList(state.tracks)}</section>`;
}
function radio() {
  const directory = ['SomaFM', 'Xiph'].includes(state.radioTab);
  const list = state.radioTab === 'Presets' ? state.stations.filter(s => s.preset) : state.radioTab === 'My stations' ? state.stations : state.directory;
  state.visibleStations = list;
  return '<header class="recorder-hero"><h1>Radio</h1><p>Find a station and save it to your presets.</p></header>' +
    `<div class="tabs">${['Presets','SomaFM','Xiph','My stations'].map(tab => `<button data-tab="${tab}" class="${state.radioTab === tab ? 'active' : ''}">${tab}</button>`).join('')}</div>` +
    (directory ? `<form id="directory-search" class="inline-form"><input name="q" type="search" value="${esc(state.directoryQuery || '')}" placeholder="Station or genre" aria-label="Search ${state.radioTab}"><button class="secondary">Search directory</button></form>` : '') +
    `<div class="section-title"><h2>${directory ? 'Discover stations' : state.radioTab}</h2><small>${state.stations.filter(s => s.preset).length} of 8 presets</small></div><div class="station-grid">${list.map((s,i) => {
      const saved = state.stations.find(item => item.url === s.url);
      return `<article class="station" data-quick-kind="station" data-quick-index="${i}"><div class="station-top">${stationArtwork(s)}<h3>${esc(s.name)}</h3><span class="station-on-air" hidden>ON AIR</span></div><p>${esc(s.genre || new URL(s.url).hostname)}</p><div class="station-bottom"><button data-radio="${i}">▶ Tune in</button><button data-preset="${i}" aria-pressed="${!!saved?.preset}">${saved?.preset ? 'Saved preset' : 'Save preset'}</button>${state.radioTab === 'My stations' ? `<button data-station-delete="${i}" aria-label="Remove ${esc(s.name)}">×</button>` : ''}${quickButton(s.name)}</div></article>`;
    }).join('') || '<p class="empty">No matching stations. Add a stream or try another search.</p>'}</div>${directory && state.directoryCursor ? '<button class="secondary" data-action="radio-more">Show more stations</button>' : ''}<form id="station-form" class="inline-form"><input name="name" placeholder="Station name" required maxlength="200" aria-label="Station name"><input type="url" name="url" required placeholder="Paste a stream URL…" aria-label="Stream URL"><button class="secondary">+ Add station</button></form>`;
}
export function updateRadioOnAir() {
  if (state.view !== 'radio') return;
  const url = onAirStationURL();
  const active = url ? state.visibleStations?.findIndex(station => station.url === url) : -1;
  document.querySelectorAll('.station-on-air').forEach((badge, index) => {
    badge.hidden = index !== active;
  });
}
function podPage() {
  return `<section class="pod-page">
    <header class="pod-banner pod-drive"><img class="pod-drive-art" src="/weazl-stash-run.webp" alt="Weazl at the wheel with his cassette in the neon tunnel.">
      <div class="pod-drive-copy"><small>WE4ZLP0D / ${esc(state.user)}</small><div class="pod-drive-identity">
        <h1 id="pod-player-name">We4zlP0D</h1>
        <details class="pod-manage"><summary>Players <span aria-hidden="true">⌄</span></summary><div class="pod-players-menu">
          <label for="pod-device">Selected player</label><select id="pod-device"></select>
          <form id="pod-device-form"><label>Player name <input name="name" maxlength="32" required></label>
          <button class="secondary" id="pod-rename" value="rename">Rename player</button><button class="secondary" value="add">Pair new player</button></form>
          <button class="secondary" id="pod-verify" type="button" hidden>Verify card</button><small id="pod-verify-status" role="status"></small>
          <p id="pod-pair-result" role="status"></p><button class="text-button" id="pod-manage-stop" data-action="pod-stop-follow" hidden>Stop following</button>
        </div></details>
      </div><div class="pod-signal"><strong id="pod-dock" role="status">Checking dock…</strong><small id="pod-refresh-note"></small></div></div>
    </header>
    <div class="pod-sync-grid">
      <section class="pod-sync-panel" aria-labelledby="pod-sync-title"><h2 id="pod-sync-title">Sync activity</h2><div id="pod-progress"></div></section>
      <section class="pod-sync-panel pod-inventory"><h2>On the Mini</h2>
        <details class="pod-dock-report"><summary>Dock report</summary><div id="pod-music-status"></div></details>
        <details class="pod-nightly"><summary><strong>Nightly stash</strong> <span id="pod-card-edition"></span></summary>
          <div id="pod-edition"></div><small id="pod-schedule"></small><button class="text-button" data-view="flight-recorder">Open Flight Recorder ↗</button>
        </details>
        <dl class="pod-stats"><div><dt>Verified queue</dt><dd id="pod-tracks"></dd></div><div><dt>Free at last report</dt><dd id="pod-space"></dd></div><div><dt>Pending changes</dt><dd id="pod-pending"></dd></div></dl>
      </section>
    </div>
    <div id="pod-returned" hidden></div><div id="pod-library" aria-live="polite">Loading sent library…</div>
    <section class="pod-crates"><div class="section-title"><h2>New in the Crates</h2><small>Automatically selected as space allows</small></div>
      <div class="pod-crates-strip">${state.albums.map((a,i)=>`<button class="pod-album-open" data-album="${i}">${cover(a,true)}<span><strong>${esc(a.name)}</strong><small>${esc(a.artist)}</small></span></button>`).join('') || (state.podAlbumsError ? 'Could not load recent albums from the library.' : 'No recent albums available.')}</div></section>
    <details class="pod-discovery pod-compact-fold"><summary>Deep in the Crates <small>Rarely Played · Off the Radar</small></summary><dl><div><dt>Rarely Played</dt><dd>Up to 20 tracks you seldom play on the pod.</dd></div><div><dt>Off the Radar</dt><dd>Up to 20 tracks that seldom appear in your pod mixes.</dd></div></dl></details>
    <div class="pod-listening"><section class="pod-session"><div class="section-title"><h2>Desktop queue</h2><span id="pod-count"></span></div>
      <div id="pod-current"></div><details><summary>Up next</summary><div id="pod-up-next"></div></details><details id="pod-receipt"><summary>Last verified queue</summary><div id="pod-confirmed"></div></details>
      <div class="pod-source"><small id="pod-listening-status" role="status"></small><button class="text-button" id="pod-follow" data-action="pod-follow" hidden>Follow this browser</button><button class="text-button" id="pod-stop-follow" data-action="pod-stop-follow" hidden>Stop following</button></div>
      ${needleButton()}</section>
    <section class="pod-return">
      <div><h2>Back at your desk</h2><p>Resume from a bookmark saved on the player.</p><button class="secondary" data-action="we4zlp0d-return">Continue on desktop</button></div></section></div>
    <details class="pod-backup"><summary>Manual transfer</summary><button class="secondary" data-action="we4zlp0d-take" aria-controls="pod-plan" aria-expanded="false">Export queue file</button><section id="pod-plan" class="pod-plan" hidden></section></details>
  </section>`;
}

export function updatePodSession() {
  const target=$('#pod-current');
  if(!target) return;
  const bookmark=podLibraryBookmark(), t=bookmark?.item;
  const available=!!bookmark;
  const count=available ? 1+state.queue.filter(item=>!item.url).length : 0;
  const desc=available ? `${t.coverArt ? cover(t,true) : ''}<div><strong>${esc(t.title || t.id)}</strong><small>${esc(t.artist)} · <span id="pod-position"></span></small></div>` : '<p>Play a library track or drop the needle to start a queue.</p>';
  if(target._podHTML!==desc){target.innerHTML=desc;target._podHTML=desc;}
  if(available){
    $('#pod-position').textContent=duration(bookmark.seconds);
  }
  $('#pod-count').textContent=count ? `${count} ${count===1?'track':'tracks'}` : '';
  const next = $('#pod-up-next');
  const queue = queueRows();
  if (next._podHTML !== queue) {next.innerHTML = queue;next._podHTML = queue;}
  document.querySelector('[data-action="we4zlp0d-take"]').disabled=!available;
}
export function renderMain() {
  document.dispatchEvent(new Event('quick-actions-close'));
  let html = '';
  if (state.loading) html = '<p class="empty" role="status">Loading your collection…</p>';
  else if (state.error) html = `<p class="empty" role="alert">${esc(state.error)}</p><button class="secondary" data-action="retry">Try again</button>`;
  else if (state.query) html = head('LIBRARY SEARCH', `Results for “${state.query}”`, 'Albums and up to 100 tracks from Navidrome.') + '<h2>Albums</h2>' + (state.albums.length ? albums() : '<p class="empty">No matching albums.</p>') + '<h2>Tracks</h2>' + trackList(state.tracks);
  else switch (state.view) {
    case 'home': html = home(); break;
    case 'songs': html = head('THE COLLECTION','Songs','Browse all songs in your library.') + trackList(state.tracks) + (state.more ? '<button class="secondary" data-action="browse-more">Load more songs</button>' : ''); break;
    case 'artists': html = head('THE COLLECTION','Artists','Browse artists, then their albums.') + '<div class="station-grid">' + state.artists.map((a,i)=>`<button class="station" data-artist="${i}"><h3>${esc(a.name)}</h3><p>${a.albumCount || 0} albums</p></button>`).join('') + '</div>' + (state.more ? '<button class="secondary" data-action="browse-more">Load more artists</button>' : ''); break;
    case 'artist': html = head('THE COLLECTION / ARTIST',state.artist?.name || '', 'Albums by this artist.') + albums(); break;
    case 'albums': html = head('THE COLLECTION','Dig into your crates.','Recently added to your Navidrome library.') + albums() + (state.more ? '<button class="secondary" data-action="more">Load more albums</button>' : ''); break;
    case 'album': html = head('THE COLLECTION / ALBUM',state.album?.name || '',state.album?.artist || '') + '<div class="hero-actions"><button class="primary" data-action="play-list">▶ Play album</button><button class="secondary" data-action="save-tracks">Save album</button><button class="secondary" data-download-collection="album">Download album ZIP</button></div>' + trackList(state.tracks); break;
    case 'favorites': html = head('THE COLLECTION','Only the keepers.','Your favorites, saved on Navidrome.') + trackList(state.tracks); break;
    case 'playlists': html = head('YOUR PLAYLISTS','Handpicked. Zero filler.','These playlists live in your Navidrome account.') + '<button class="primary" data-action="new-playlist">+ New playlist</button><div class="station-grid playlist-grid">' + state.playlists.map((p,i) => `<div class="playlist-tile" data-quick-kind="playlist" data-quick-index="${i}"><button class="station" data-playlist="${i}"><span class="eyebrow">${p.songCount || 0} TRACKS / ${esc(p.owner)}</span><h3>${esc(p.name)} ↗</h3></button>${quickButton(p.name)}</div>`).join('') + '</div>'; break;
    case 'playlist': {
      const p = state.playlist, own = p?.owner === state.connection?.username;
      html = head('NAVIDROME PLAYLIST',p?.name || '',`${state.tracks.length} tracks · ${p?.owner || ''}`) + `<div class="hero-actions"><button class="primary" data-action="play-list">▶ Play playlist</button><button class="secondary" data-download-collection="playlist">Download playlist ZIP</button>${own ? '<button class="secondary" data-action="save-tracks">Copy tracks</button><button class="secondary" data-action="rename-playlist">Rename</button><button class="secondary" data-action="append-queue">Add queue</button><button class="secondary" data-action="delete-playlist">Delete</button>' : ''}</div>` + trackList(state.tracks,own); break;
    }
    case 'queue': html = head('YOUR PLAY QUEUE','The queue is yours.',`${state.queue.length} tracks up next.`) + '<div id="list-queue-sync" class="queue-sync" role="status" hidden></div><div class="hero-actions"><button class="primary" data-action="save-queue">Save to playlist</button><button class="secondary" data-action="clear-queue">Clear queue</button></div>' + queueRows(); break;
    case 'radio': html = radio(); break;
    case 'we4zlp0d': html = podPage(); break;
  }
  const content = $('#content');
  // Background library updates can render again while the trip form is open.
  if (!(content.querySelector('.pod-page') && state.view === 'we4zlp0d' &&
        !state.query && !state.loading && !state.error)) content.innerHTML = html;
  if (state.view === 'we4zlp0d' && !state.query) {updatePodSession();drawPodStatus();refreshPodLibrary();}
  if (state.view === 'queue') drawPodStatus();
  updateRadioOnAir();
  $('#radio-preset-count').textContent = `${state.stations.filter(s => s.preset).length} presets`;
  $('#breadcrumb').textContent = state.query ? 'SEARCH' : state.view.toUpperCase();
  document.querySelectorAll('nav [data-view]').forEach(b => {b.classList.toggle('active',b.dataset.view === state.view);b.setAttribute('aria-current', b.dataset.view === state.view ? 'page' : 'false');});
}
function queueRows() {
  return state.queue.map((t,i) => `<div class="queue-item" data-quick-kind="queue" data-quick-index="${i}"><button data-queue-play="${i}"><span class="queue-number">${String(i+1).padStart(2,'0')}</span><span><strong>${esc(t.title)}</strong><small>${esc(t.artist)}</small></span></button><button class="icon-button" data-move="${i}" aria-label="Move ${esc(t.title)} up" ${i === 0 ? 'disabled' : ''}>↑</button><button class="icon-button" data-remove="${i}" aria-label="Remove ${esc(t.title)} from queue">×</button>${quickButton(t.title)}</div>`).join('') || '<p class="empty">Room for the next good thing.<br>Add a track with +.</p>';
}
export function renderQueue() {
  updatePodSession();
  document.dispatchEvent(new Event('quick-actions-close'));
  $('#queue-count').textContent = String(state.queue.length).padStart(2,'0');
  $('#queue').innerHTML = queueRows();
  if (state.view === 'queue') renderMain();
}
export function renderPlayer() {
  updatePodSession();
  updateRadioOnAir();
  const flight = state.flightPlayback;
  const station = flight?.manifest.tracks.find(t => t.stationId === flight.station);
  const t = flight ? {title:station.name,artist:"Flight Recorder",album:flight.manifest.name,duration:flight.manifest.durationMs/1000} : state.current;
  $('#now-actions').hidden = !!flight || !t;
  const playing = flight ? !flight.paused : state.playing;
  $('.player').classList.toggle("recorder-active",!!flight);
  $('#build-mood').disabled = !!state.remote || !!state.remotePending || !!flight || !t || !!t.url || !!state.mood?.running;
  const meta = t?.url ? state.radioMetadata : null;
  const title = meta?.title || t?.title || 'Ready when you are.';
  const subtitle = flight ? [flight.manifest.name,flight.inGap?'No recording at this time':''].filter(Boolean).join(' · ') : t?.url ? (meta?.title ? [meta.artist,t.title].filter(Boolean).join(' · ') : 'Live radio') : t ? [t.artist,t.album].filter(Boolean).join(' · ') : 'Pick a track or a frequency.';
  $('#now-title').textContent = title;$('#now-title').title = title;
  $('#now-artist').textContent = subtitle;$('#now-artist').title = subtitle;
  if ('mediaSession' in navigator && 'MediaMetadata' in window) navigator.mediaSession.metadata = t ? new MediaMetadata({title,artist:meta?.artist || (t.url ? t.title : t.artist),album:t.url ? t.title : t.album}) : null;
  $('#now-cover').innerHTML = t && !flight ? cover(t,true) : '<img src="appicon.png" alt="" class="mini-cover">';
  $('#play').textContent = playing ? 'Ⅱ' : '▶';
  $('#play').setAttribute('aria-label',playing ? 'Pause' : 'Play');
  $('#duration').textContent = t ? duration(t.duration) : '0:00';
  $('#source').textContent = state.remote ? 'ON '+state.remote.name : flight ? 'RECORDER' : t?.url ? 'RADIO' : 'LIBRARY';
  if (flight) {const offset=flight.position();$('#elapsed').textContent=duration(offset/1000);$('#seek').value=offset/flight.manifest.durationMs*100;}
  if(state.remote){$('#elapsed').textContent=duration(state.remote.state.positionMs/1000);$('#seek').value=state.remote.state.durationMs?state.remote.state.positionMs/state.remote.state.durationMs*100:0;}
  $('#seek').disabled = !t || !!t.url;
  $('#favorite').textContent = !flight && t && state.favorites.has(t.id) ? '♥' : '♡';
  $('#favorite').disabled = !!flight || !t || !!t.url;
  $('#favorite').setAttribute('aria-pressed',String(!flight && !!t && state.favorites.has(t.id)));
  $('#next').disabled = !!flight || !state.queue.length;
  $('#previous').disabled = !!flight;$('#shuffle').disabled=!!flight;
  if ('mediaSession' in navigator) navigator.mediaSession.playbackState = t ? (playing?'playing':'paused') : 'none';
}
