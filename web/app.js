import {changePodAlbum, openPodAlbum, refreshPodLibrary, turnAlbumPage} from './pod-library.js';
import {stopPodStatus,followPodBrowser,stopFollowingPod} from './pod-status.js';
import {bindQuickActions, cancelQuickActions} from './quick-actions.js';
import {state, $, esc, radioTrack, toast, track} from './state.js';
import {api, library, saveState, cancelSave, flushState} from './api.js';
import {renderMain, renderPlayer, renderQueue} from './render.js';
import {navigate, refreshPlaylists, cancelNavigation} from './navigation.js';
import {audio, play, toggle, next, previous, playList, enqueue, stop, resetPlayer} from './player.js';
import {account, help, closeModal, playlistDialog, addToPlaylistDialog, confirmDelete, passwordDialog} from './dialogs.js';
import {bindAuth, openConnection} from './auth.js';
import {openLLMSettings} from './llm-settings.js';
import {openAdminSettings} from './admin-settings.js';
import {buildMood, cancelMood} from './mood.js';
import {closeFlightRecorder} from './flight-recorder.js';
import {flightAPI} from './flight-api.js';
import {takeOnWe4zlP0D, continueOnDesktop} from './we4zlp0d.js';
let searchTimer;
function signedOut() {
 stopPodStatus();
 cancelQuickActions();
 closeFlightRecorder();
 cancelMood(true);
  cancelNavigation(); cancelSave(); clearTimeout(searchTimer); resetPlayer();
  state.user = '';state.admin = false;state.connection = null;state.queue = [];state.stations = [];state.tracks = [];state.albums = [];state.playlists = [];state.directory = [];state.favorites.clear();
  state.album = null;state.playlist = null;state.view = 'home';state.query = '';state.radioTab = 'Presets';
  $('.app').hidden = true;$('#login-screen').hidden = false;$('#toast').hidden = true;closeModal();
  $('#content').replaceChildren();$('#queue').replaceChildren();
}
async function action(button) {
  const d = button.dataset;
  if (d.albumPage) {await turnAlbumPage(Number(d.albumPage));return;}
  if (d.podAlbum) {openPodAlbum(d.podAlbum);return;}
  if (d.albumSync) {await changePodAlbum(d.podId,d.albumSync);return;}
  if (d.returnId) {
    if (state.remote || state.remotePending) throw new Error('Select this browser as output first.');
    const data = await library('getSong',{id:d.returnTrack});
    if (!button.isConnected || !data.song) return;
    await play({...track(data.song), position:Number(d.returnMs)/1000},false);
    await flightAPI('portable/returned-bookmark','POST',{id:d.returnId});
    if (button.isConnected) $('#pod-returned').hidden = true;
    return;
  }
  if (d.shelf) { const shelf = $('#fresh-shelf');shelf?.scrollBy({left:Number(d.shelf) * shelf.clientWidth * 0.8,behavior:'auto'}); }
  if (d.view) {clearTimeout(searchTimer);await navigate(d.view);}
  if (d.podKind) {
    if (d.podKind==='track') {const data=await library('getSong',{id:d.podId});await play(track(data.song));}
    else {state[d.podKind]={id:d.podId};await navigate(d.podKind);}
  }
  if (d.artist !== undefined) {state.artist=state.artists[Number(d.artist)];await navigate('artist');}
  if (d.album !== undefined) {state.album = state.albums[Number(d.album)];await navigate('album');}
  if (d.playlist !== undefined) {state.playlist = state.playlists[Number(d.playlist)];await navigate('playlist');}
  if (d.play !== undefined) await play(state.tracks[Number(d.play)]);
  if (d.enqueue !== undefined) enqueue(state.tracks[Number(d.enqueue)]);
  if (d.addTrack !== undefined) addToPlaylistDialog([state.tracks[Number(d.addTrack)]],'this track');
  if (d.remove !== undefined) {state.queue.splice(Number(d.remove),1);renderQueue();renderPlayer();saveState();}
  if (d.move !== undefined) {const i = Number(d.move);[state.queue[i-1],state.queue[i]] = [state.queue[i],state.queue[i-1]];renderQueue();saveState();}
  if (d.queuePlay !== undefined) {const [t] = state.queue.splice(Number(d.queuePlay),1);await play(t);renderQueue();saveState();}
  if (d.tab) {state.radioTab = d.tab;state.directoryQuery = '';await navigate('radio');}
  if (d.radio !== undefined) await play(radioTrack(state.visibleStations[Number(d.radio)]));
  if (d.preset !== undefined) {
    const entry = state.visibleStations[Number(d.preset)];let saved = state.stations.find(s => s.url === entry.url);
    if (!saved?.preset && state.stations.filter(s => s.preset).length >= 8) {toast('Eight presets full. Remove a preset first.');return;}
    if (!saved) {saved = {...entry,preset:false};state.stations.push(saved);}
    saved.preset = !saved.preset;renderMain();saveState();
  }
  if (d.stationDelete !== undefined) {const url = state.visibleStations[Number(d.stationDelete)].url;state.stations = state.stations.filter(s => s.url !== url);renderMain();saveState();}
  if (d.playlistRemove !== undefined) {await api('playlists','POST',{id:state.playlist.id,remove:[Number(d.playlistRemove)]});await navigate('playlist');await refreshPlaylists();}
  switch (d.action) {
    case 'we4zlp0d-take': takeOnWe4zlP0D();break;
    case 'we4zlp0d-return': continueOnDesktop();break;
    case 'save-queue': addToPlaylistDialog([state.current?.url ? state.resume : state.current,...state.queue],'the queue');break;
    case 'save-tracks': addToPlaylistDialog(state.tracks,state.view === 'album' ? 'this album' : 'these tracks');break;
    case 'clear-queue': state.queue = [];renderQueue();renderPlayer();saveState();break;
    case 'pod-follow': await followPodBrowser();break;
    case 'pod-stop-follow': await stopFollowingPod();break;
    case 'resume': {
      const out = await library('getRandomSongs',{size:40});
      const unique = [...new Map((out.randomSongs?.song || []).map(t => [t.id,track(t)])).values()];
      if (!unique.length) {toast('No playable tracks returned by your library.');break;}
      if (state.mood) state.mood.followQueue = false;
      playList(unique);
      if (unique.length < 40) toast(`Started a random track; ${unique.length-1} tracks available for the queue.`);
      break;
    }
    case 'retry': await navigate(state.view,state.query);break;
    case 'pod-library-refresh': await refreshPodLibrary();break;
    case 'radio-more': await navigate('radio','',true);break;
    case 'browse-more': await navigate(state.view,'',true);break;
    case 'more': await navigate('albums','',true);break;
    case 'play-list': playList([...state.tracks]);break;
    case 'new-playlist': playlistDialog('new');break;
    case 'rename-playlist': playlistDialog('rename');break;
    case 'delete-playlist': confirmDelete();break;
    case 'append-queue': {
      const ids = state.queue.filter(t => !t.url).map(t => t.id);
      if (!ids.length) {toast('Add some library tracks to your queue first.');break;}
      await api('playlists','POST',{id:state.playlist.id,songIds:ids});await navigate('playlist');await refreshPlaylists();toast('Queue added to your Navidrome playlist.');break;
    }
  }
  if (button.classList.contains('dialog-close')) closeModal();
  if (button.id === 'mobile-account') {closeModal();account();}
  if (button.id === 'configure-llm') {await openLLMSettings();}
  if (button.id === 'configure-admin') {await openAdminSettings();}
  if (button.id === 'change-password') {await passwordDialog();}
  if (button.id === 'configure-connection') {closeModal();await openConnection();}
  if (button.id === 'logout') {await flushState();await api('logout','POST',{});signedOut();}
}
document.addEventListener('click',event => {
  const button = event.target.closest('button');if (button?.matches('[data-quick-open],[data-download-collection]')) return;if (!button || button.disabled || button.type === 'submit' && button.closest('form')) return;
  if (!Object.keys(button.dataset).length && !['logout','mobile-account','configure-connection','configure-llm','configure-admin','change-password'].includes(button.id) && !button.classList.contains('dialog-close')) return;
  button.disabled = true;action(button).catch(error => toast(error.message)).finally(() => {button.disabled = false;});
});
$('.brand').addEventListener('click',event => {event.preventDefault();navigate('home');});
$('#search').addEventListener('input',event => {clearTimeout(searchTimer);const query = event.target.value.trim();searchTimer = setTimeout(() => navigate(state.view,query),180);});
$('#play').onclick = toggle;$('#next').onclick = () => next();$('#previous').onclick = previous;
$('#stop').onclick = () => {stop();renderPlayer();};
$('#save-queue').onclick = () => addToPlaylistDialog([state.current?.url ? state.resume : state.current,...state.queue],'the queue');
$('#clear-queue').onclick = () => {state.queue = [];renderQueue();renderPlayer();saveState();};
$('#shuffle').onclick = () => {for (let i=state.queue.length-1;i>0;i--) {const j=Math.floor(Math.random()*(i+1));[state.queue[i],state.queue[j]]=[state.queue[j],state.queue[i]];}renderQueue();saveState();};
$('#favorite').onclick = async () => {
  const t = state.current;if (!t || t.url) return;
  const star = !state.favorites.has(t.id);$('#favorite').disabled = true;
  try {await api('favorite','POST',{id:t.id,star});star ? state.favorites.add(t.id) : state.favorites.delete(t.id);renderPlayer();if (['favorites','home'].includes(state.view)) await navigate();}
  catch (error) {toast(error.message);renderPlayer();}
};
$('#build-mood').onclick = () => buildMood().catch(error => toast(error.message));
$('#account').onclick = account;$('#help').onclick = help;
document.addEventListener('submit',event => {
  if (event.target.id === 'directory-search') {event.preventDefault();state.directoryQuery = new FormData(event.target).get('q');navigate('radio');}
  if (event.target.id === 'station-form') {
    event.preventDefault();const data = new FormData(event.target);const url = new URL(data.get('url'));
    if (!['http:','https:'].includes(url.protocol) || url.username || url.password) {toast('Use an http or https URL without embedded credentials.');return;}
    if (state.stations.some(s => s.url === url.href)) {toast('This station is already saved.');return;}
    state.stations.push({name:data.get('name'),url:url.href,preset:false});state.radioTab = 'My stations';renderMain();saveState();
  }
});
document.addEventListener('keydown',event => {
  if (!state.user || event.ctrlKey || event.metaKey || event.altKey || $('#modal').open) return;
  if (event.key === 'Escape') {clearTimeout(searchTimer);$('#search').blur();navigate(state.view);return;}
  if (event.target.matches('input,textarea,select') || event.target.isContentEditable) return;
  if (event.key === '/') {event.preventDefault();$('#search').focus();}
  if (event.code === 'Space' && !event.target.closest('button,a')) {event.preventDefault();toggle();}
  if (event.key.toLowerCase() === 'm') buildMood().catch(error => toast(error.message));
  if (event.key === 'n') next();if (event.key === 'p') previous();if (event.key === '?') help();
  if (/^[1-6]$/.test(event.key)) navigate(['home','albums','favorites','playlists','radio','queue'][Number(event.key)-1]);
});
$('#modal').addEventListener('close',() => {if (!$('#modal').open) $('#modal-content').replaceChildren();});
document.addEventListener('error',event => {if (event.target.matches?.('img.album-art,img.mini-cover')) {event.target.src = '/appicon.png';event.target.classList.add('art-2');}},true);
bindQuickActions();
bindAuth(signedOut);
