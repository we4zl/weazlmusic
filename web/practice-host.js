import {state, $, toast} from './state.js';
import {audio, toggle} from './player.js';
import {closeModal} from './dialogs.js';

const sessions = new Map();
let visit, frame, goingBack = false;

function closePractice() {
  if (!frame) return;
  const dialog = $('#modal');
  dialog.removeEventListener('cancel', cancel);
  dialog.classList.remove('practice-dialog');
  dialog.removeAttribute('aria-label');
  closeModal();
  frame.remove();
  frame = null;
}

export function clearPractice() {
  visit = null;
  goingBack = false;
  closePractice();
  sessions.clear();
}

function back() {
  if (goingBack || history.state?.practice?.visit !== visit?.id) return;
  goingBack = true;
  history.back();
}

function cancel(event) {
  event.preventDefault();
  back();
}

function show(screen) {
  const dialog = $('#modal');
  frame = document.createElement('iframe');
  frame.title = 'Learn song';
  frame.practiceSession = {
    volume:audio.volume, picker:visit.picker, back,
    openSong(key,id) {
      visit.song = '/practice/desk.html?' + new URLSearchParams({[key]:id,picker:'1'});
      enter('song');
    },
    settingsFor(source,id) {
      const key = JSON.stringify([...visit.account,source,id]);
      if (!sessions.has(key)) sessions.set(key, {});
      return sessions.get(key);
    }
  };
  frame.src = screen === 'picker' ? '/practice/picker.html' : visit.song;
  $('#modal-content').replaceChildren(frame);
  dialog.classList.add('practice-dialog');
  dialog.setAttribute('aria-label','Learn song');
  dialog.addEventListener('cancel', cancel);
  if (!dialog.open) dialog.showModal();
  frame.focus();
}

// The host owns both steps. Initial iframe loads add no nested history entries.
function enter(screen) {
  history.pushState({...history.state,practice:{visit:visit.id,screen}}, '');
  show(screen);
}

window.addEventListener('popstate', event => {
  goingBack = false;
  const entry = event.state?.practice;
  if (visit && entry?.visit === visit.id && state.user === visit.account[0]) {
    if (!frame && !state.remote && state.playing) toggle().catch(error => toast(error.message));
    show(entry.screen);
  } else closePractice();
});

export async function openPractice(track) {
  if (!state.remote && state.playing) await toggle();
  if (!state.user || frame) return;
  visit = {
    id:crypto.getRandomValues(new Uint32Array(4)).join('-'),
    account:[state.user,state.connection?.url,state.connection?.username],
    picker:{}, song:track && '/practice/desk.html?' + new URLSearchParams({id:track.id})
  };
  enter(track ? 'song' : 'picker');
}
