import {cover} from './render.js';
import {library} from './api.js';
import {modal} from './dialogs.js';
import {state, $, esc, duration} from './state.js';
import {flightAPI, selectedPod, flightIdentity} from './flight-api.js';
let controller, generation=0, shownIdentity, artworkIdentity;
let visibleAlbums = [];
const albumsPerPage = 8;
let albumPage = 0, artwork = new Map();

export function turnAlbumPage(step) {
  albumPage += step;
  return refreshPodLibrary();
}
export async function refreshPodLibrary() {
  const target=$('#pod-library');
  if (!target || state.view!=='we4zlp0d') return;
  controller?.abort(); controller=new AbortController();
  const gen=++generation, pod=selectedPod(), identity=flightIdentity();
  const key=JSON.stringify([identity,pod]);
  if(shownIdentity!==key) {target.textContent='Loading sent library…';target._lastHTML='';shownIdentity=key;visibleAlbums=[];albumPage=0;}
  const signal = controller.signal;
  try {
    const {data}=await flightAPI('portable/library','GET',undefined,undefined,signal);
    if(gen!==generation || !target.isConnected || pod!==selectedPod() || identity!==flightIdentity()) return;
    if(artworkIdentity!==identity) {artwork=new Map();artworkIdentity=identity;}
    const cache=artwork;
    const ordered=data.albums.sort((a,b)=>a.name.localeCompare(b.name) || a.id.localeCompare(b.id));
    const pages=Math.ceil(ordered.length/albumsPerPage);
    albumPage=Math.max(0,Math.min(albumPage,pages-1));
    const start=albumPage*albumsPerPage;
    const albums=await Promise.all(ordered.slice(start,start+albumsPerPage).map(async item=>{
      let meta=cache.get(item.id);
      if(!meta) {
        try {
          const result=await library('getAlbum',{id:item.id},signal);
          meta=result.album || {};
          cache.set(item.id,meta);
        } catch(error) {if(error.name==='AbortError') throw error;meta={};}
      }
      return {...item,artist:meta.artist, songs:meta.song || [], coverArt:meta.coverArt || meta.song?.find(t=>t.coverArt)?.coverArt};
    }));
    if(gen!==generation || !target.isConnected || pod!==selectedPod() || identity!==flightIdentity()) return;
    visibleAlbums = albums;
    const shelf = (title, kind, items) => `<details class="pod-compact-fold" data-pod-shelf="${kind}"><summary>${title} <small>${items.length} sent</small></summary><div class="pod-sent-list">${items.map(item=>`<button class="secondary" data-pod-kind="${kind}" data-pod-id="${esc(item.id)}"><strong>${esc(item.name)}</strong><small>${item.tracks.length} tracks · ${statusName(item.status)}</small></button>`).join('') || '<p>Nothing sent to this player yet.</p>'}</div></details>`;
    const count = ordered.filter(album => !['dropped','removed'].includes(album.status)).length;
    const pager = pages > 1 ? `<div class="pod-album-pager" role="group" aria-label="Album pages">
      <button class="secondary" data-album-page="-1" aria-label="Previous album page" ${albumPage===0?'disabled':''}>←</button>
      <small>Page ${albumPage+1} of ${pages}</small>
      <button class="secondary" data-album-page="1" aria-label="Next album page" ${albumPage===pages-1?'disabled':''}>→</button></div>` : '';
    const html = `<section class="pod-warez"><div class="pod-section-title"><h2>My WAR3Z</h2><small>${count} sent ${count === 1 ? 'album' : 'albums'}</small>${pager}</div>
    ${albums.length ? '<ul class="pod-warez-list">' + albums.map(albumRow).join('') + '</ul>' : '<p>Send an album to this player to find it here.</p>'}</section>
    <div class="pod-sent-folds">${shelf('Playlists','playlist',data.playlists)}${shelf('Sent songs','track',data.tracks)}</div>`;
    if (target._lastHTML !== html) {
      const open = [...target.querySelectorAll('details[open]')].map(el => el.dataset.podShelf);
      const focus = document.activeElement?.dataset;
      target.innerHTML = html;
      target._lastHTML = html;
      for (const fold of target.querySelectorAll('details')) fold.open = open.includes(fold.dataset.podShelf);
      if (focus?.albumSync && focus.podId) target.querySelector(`[data-album-sync][data-pod-id="${CSS.escape(focus.podId)}"]`)?.focus({preventScroll:true});
      if (focus?.albumPage) (target.querySelector(`[data-album-page="${CSS.escape(focus.albumPage)}"]:enabled`) || target.querySelector('[data-album-page]:enabled'))?.focus({preventScroll:true});
    }
  } catch(error) {
    if(error.name!=='AbortError' && gen===generation && target.isConnected && pod===selectedPod() && identity===flightIdentity()) {
      target._lastHTML='';
      target.innerHTML=!pod && error.code==='unavailable' ? '<h2>My WAR3Z</h2><p>Pair a player to see its sent albums.</p>' :
        '<p role="status">'+esc(error.message)+'</p><button class="secondary" data-action="pod-library-refresh">Retry sent library</button>';
    }
  }
}

function statusName(status) {
  return {queued:'Queued', syncing:'Syncing', publishing:'Publishing', delivered:'Delivered', removing:'Removal pending', dropped:'Dropped', removed:'Removed'}[status] || 'Pending';
}

function anotherSource(album) {
  if (state.albums.some(item => item.id === album.id)) return 'Album · New in the Crates';
  const first = album.sources?.[0];
  return first ? first.tracks.length + (first.tracks.length === 1 ? ' track · ' : ' tracks · ') + first.name : '';
}

function dropDetail(album) {
  if (state.albums.some(item => item.id === album.id)) return 'The full album remains eligible through New in the Crates while space allows.';
  const names = [...new Set(album.sources?.map(source => source.name) || [])];
  return names.length ? 'Tracks selected by ' + names.join(', ') + ' stay eligible.' : 'This changes the sent selection for this player.';
}

function albumRow(album) {
  const {id, name, artist, status} = album;
  const undo = ['removing','dropped','removed'].includes(status);
  const action = status === 'removed' ? 'Send again' : undo ? 'Undo drop' : 'Drop from sync';
  const button = `<button class="secondary pod-drop-button ${undo ? 'pod-undo' : ''}" data-album-sync="${undo ? 'undo' : 'drop'}" data-pod-id="${esc(id)}" aria-label="${action} · ${esc(name)}">${action}</button>`;
  if (status === 'dropped' || status === 'removed') return `<li class="pod-drop-notice"><span><strong>${esc(name)}</strong> ${status === 'removed' ? 'removed after sync.' : 'dropped from My WAR3Z.'} ${esc(dropDetail(album))}</span>
    ${button}<button class="text-button" data-album-sync="dismiss" data-pod-id="${esc(id)}" aria-label="Dismiss drop notice for ${esc(name)}">×</button></li>`;
  const active = status === 'syncing' || status === 'publishing';
  const tracks = album.tracks.length;
  const percent = Math.min(99, Math.floor(100 * (album.completed || 0) / Math.max(1, tracks)));
  const meter = active ? ` · ${percent}%<progress max="100" value="${percent}" aria-label="Sync progress for ${esc(name)}" aria-valuetext="${percent} percent, ${album.completed || 0} of ${tracks} tracks on card"></progress>` : '';
  return `<li class="pod-warez-row">
    <button class="pod-album-open" data-pod-album="${esc(id)}" aria-label="Open ${esc(name)}">${cover(album, true)}<span><strong>${esc(name)}</strong><small>${esc(artist || '')}</small></span></button>
    <span class="pod-album-state is-${esc(status)}">${statusName(status)}${meter}</span>
    <small class="pod-album-source">${esc(anotherSource(album))}</small>${button}
    ${undo ? `<small class="pod-drop-reason">${esc(dropDetail(album))}</small>` : ''}</li>`;
}

export async function changePodAlbum(id, action) {
  await flightAPI('portable/library', 'PATCH', {id, action});
  await refreshPodLibrary();
}

export function openPodAlbum(id) {
  const album = visibleAlbums.find(item => item.id === id);
  if (!album) return;
  const sources = [...new Set(album.sources?.map(source => source.name) || [])];
  if (state.albums.some(item => item.id === id)) sources.push('New in the Crates · full album eligible as space allows');
  const tracks = album.songs;
  const multidisc = tracks.some(track => Number(track.discNumber) > 1);
  modal(`<div class="pod-album-detail"><h2>${esc(album.name)}</h2>${cover(album, true)}
    <p>${esc(album.artist || '')} · ${statusName(album.status)}</p>
    <h3>Also selected by</h3>
    ${sources.length ? '<ul>' + sources.map(name => '<li>' + esc(name) + '</li>').join('') + '</ul>' : '<p>No other sent or queue selections.</p>'}
    <h3>Tracks</h3>${tracks.length ? '<ol>' + tracks.map(song => {
     const kept = album.sources?.filter(source => source.tracks.includes(song.id)).map(source => source.name) || [];
     return `<li>${multidisc ? '<small>Disc ' + esc(song.discNumber || 1) + '</small> · ' : ''}<strong>${esc(song.title)}</strong> <time>${duration(song.duration)}</time>${kept.length ? '<small> · ' + esc(kept.join(', ')) + '</small>' : ''}</li>`;
    }).join('') + '</ol>' : '<p>Track list is currently unavailable.</p>'}</div>`);
}
