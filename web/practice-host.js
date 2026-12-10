import {state, $} from './state.js';
import {audio, toggle} from './player.js';
import {closeModal} from './dialogs.js';

const sessions = new Map();
let frame;

export function clearPractice() {
  if (frame) closeModal();
  sessions.clear();
}

export async function openPractice(track) {
  if (!state.remote && state.playing) await toggle();
  const owner = state.user;
  if (!owner || frame) return;
  const account = [owner,state.connection?.url,state.connection?.username];
  const dialog = $('#modal');
  frame = document.createElement('iframe');
  frame.title = 'Learn song';
  frame.practiceSession = {volume:audio.volume, settingsFor(source,id) {
    const key = JSON.stringify([...account,source,id]);
    if (!sessions.has(key)) sessions.set(key, {});
    return sessions.get(key);
  }};
  frame.src = track ? '/practice/desk.html?' + new URLSearchParams({id:track.id}) : '/practice/picker.html';
  function leave(event) {
    if (event.origin === location.origin && event.source === frame?.contentWindow && event.data === 'weazl-practice-close') closeModal();
  }
  window.addEventListener('message', leave);
  dialog.addEventListener('close', () => {
    window.removeEventListener('message', leave);
    dialog.classList.remove('practice-dialog');
    dialog.removeAttribute('aria-label');
    frame?.remove();
    frame=null;
  }, {once:true});
  dialog.classList.add('practice-dialog');
  dialog.setAttribute('aria-label','Learn song');
  $('#modal-content').replaceChildren(frame);
  dialog.showModal();
  frame.focus();
}
