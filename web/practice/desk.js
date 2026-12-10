import {bindPin} from './pins.js';
import {icon} from './icons.js';
import {PracticeAudio} from './audio.js';
import {Waveform, clamp, time, readTime} from './wave.js';

const $ = id => document.getElementById(id);
const status = msg => { $('status').textContent = msg; $('status').hidden = !msg; };
const session = window.frameElement?.practiceSession;
const query = new URLSearchParams(location.search);
const youtube = query.has('yt');
const id = query.get(youtube ? 'yt' : 'id');
const source = '/api/practice/youtube/' + encodeURIComponent(id);
const s = session?.settingsFor(youtube ? 'youtube' : 'library',id) || {};
Object.assign(s, {position:0, rate:1, capo:0, fine:0, vox:0, a:null, b:null, loop:false, ...s, playing:false});
let track, audio, starting = false, generation = 0, tone;
const wave = new Waveform({seek, select, changed:showPhrase,
  beginScrub() {
    const resume = s.playing || starting;
    generation++; starting=false;
    if (s.playing) { s.position=audio.position(s); s.playing=false; render(); }
    audio.startAudition(s,err=>status(err.message));
    return resume;
  },
  previewScrub(pos) { $('elapsed').value=time(pos,1); audio?.auditionAt(pos); },
  endScrub(pos,resume) {
    if (!audio) return;
    audio.stopAudition(); seek(pos);
    if (resume) play(); else audio.pause();
  }
});
function showPhrase(a,b) {
  if (document.activeElement !== $('phrase-a')) $('phrase-a').value = a == null ? '' : time(a,2);
  if (document.activeElement !== $('phrase-b')) $('phrase-b').value = b == null ? '' : time(b,2);
}
function render() {
  $('play').innerHTML = icon(s.playing ? 'pause':'play');
  $('play').setAttribute('aria-label',s.playing ? 'Pause':'Play');
  $('back').lastElementChild.textContent = s.playing ? '2.5s':'0.5s';
  $('forward').lastElementChild.textContent = s.playing ? '5s':'0.5s';
  $('loop').disabled = s.a == null;
  $('loop').setAttribute('aria-pressed',s.loop);
  $('loop').lastElementChild.textContent = s.loop ? 'Looping':'Loop phrase';
  for (const el of document.querySelectorAll('[data-rate]')) el.setAttribute('aria-pressed', +el.dataset.rate === s.rate);
  const signed = n => n > 0 ? '+'+n : n === 0 ? '0' : '−'+Math.abs(n);
  $('pitch-value').value = signed(s.capo)+' st';
  $('pitch-up').disabled = s.capo === 12; $('pitch-down').disabled = s.capo === -12;
  $('fine').value = s.fine; $('cents').value = signed(s.fine)+' ¢';
  $('fine-reset').disabled = s.fine === 0;
  $('vox').value = s.vox; $('vox-value').value = s.vox ? s.vox+'%' : 'Off';
  showPhrase(s.a,s.b);
  wave.region();
  paintPosition(s.position);
}
function paintPosition(pos) {
  $('elapsed').value = time(pos,1);
  wave.mark(pos);
}
function tick() {
  if (!s?.playing) return;
  s.position = audio.position(s);
  if (s.position >= track.duration && !s.loop) { pause(); return; }
  if (!document.hidden) paintPosition(s.position);
}
function change(fn) {
  if (s.playing) s.position = audio.position(s);
  fn();
  if (s.playing) audio.apply(s);
  render();
}
function seek(to) {
  change(() => {
    s.position = clamp(to,0,track.duration);
    if (s.loop && (s.position<s.a || s.position>=s.b)) s.loop = false;
  });
}
function select(a,b) {
  change(() => {
    s.a = a; s.b = b;
    if (s.loop && (s.position<a || s.position>=b)) s.position = a;
  });
}
function nudge(direction) {
  const step = s.playing ? (direction < 0 ? 2.5 : 5) : 0.5;
  seek((s.playing ? audio.position(s) : s.position) + direction * step);
}
function pause() {
  if (!s?.playing) return;
  s.position = audio.position(s);
  s.playing = false;
  audio.apply(s);
  audio.pause();
  render();
}
async function play() {
  if (starting) return;
  const player = audio, run=++generation;
  starting = true;
  status('Opening audio…');
  try {
    await player.ready();
    if (audio !== player || generation!==run) return;
    if (s.position >= track.duration) s.position = 0;
    if (s.loop && (s.position<s.a || s.position>=s.b)) s.position=s.a;
    s.playing = true;
    player.apply(s);
    render();
    status('');
  } catch (err) {
    if (player === audio && generation===run) {

      s.playing = false; starting = false; render();
      status(err.message || 'Could not start practice playback.');
    }
  } finally { if (player === audio && generation===run) starting = false; }
}
function closeSong() {
  if (s && audio) {
    if (s.playing) s.position = audio.position(s);
    s.playing = false; audio.close(); audio = null; starting = false;
  }
  stopReference();
}
function stopReference() {
  if (tone) { tone.close(); tone=null; }
  $('reference').classList.remove('sounding');
}
$('reference').onclick=async () => {
  if (tone) {stopReference();return;}
  const ctx=tone=new AudioContext();
  await ctx.resume();
  if (ctx!==tone) return;
  const osc=ctx.createOscillator(), volume=ctx.createGain(), t=ctx.currentTime;
  osc.frequency.value=440;
  volume.gain.setValueAtTime(0,t); volume.gain.linearRampToValueAtTime(.07,t+.035);
  volume.gain.setValueAtTime(.07,t+1.9); volume.gain.linearRampToValueAtTime(0,t+2);
  osc.connect(volume).connect(ctx.destination);
  osc.onended=()=>{if(tone===ctx)stopReference();};
  $('reference').classList.add('sounding'); osc.start(); osc.stop(t+2);
};
function backToLibrary() {
  if (session?.back) session.back();
  else if (query.has('picker')) location.replace('./picker.html');
  else if (parent !== window) parent.postMessage('weazl-practice-close',location.origin);
  else location.replace('/');
}
if (query.has('picker')) $('change-song').lastChild.textContent = ' Change song';
document.querySelectorAll('[data-library]').forEach(el=>el.onclick=backToLibrary);
$('play').onclick=()=>s.playing ? pause() : play();
$('back').onclick=()=>nudge(-1); $('forward').onclick=()=>nudge(1);
$('loop').onclick=()=>{
  change(()=>{s.loop=!s.loop;if(s.loop)s.position=s.a;});
  if (s.loop && !s.playing) play();
};
document.querySelectorAll('[data-rate]').forEach(el=>el.onclick=()=>change(()=>s.rate=+el.dataset.rate));
$('pitch-up').onclick=()=>change(()=>s.capo=Math.min(12,s.capo+1));
$('pitch-down').onclick=()=>change(()=>s.capo=Math.max(-12,s.capo-1));
$('fine').oninput=e=>change(()=>s.fine=+e.target.value);
$('fine-reset').onclick=()=>change(()=>s.fine=0);
$('vox').oninput=e=>{s.vox=+e.target.value;audio.vox?.amount(s.vox);$('vox-value').value=s.vox?s.vox+'%':'Off';};
$('zoom-in').onclick=()=>wave.changeZoom(2); $('zoom-out').onclick=()=>wave.changeZoom(.5);
for(const key of ['a','b']) {
  const input=$('phrase-'+key);
  input.onkeydown=e=>{if(e.key==='Enter')input.blur();};
  input.onchange=()=>{
    const n=readTime(input.value), a=key==='a'?n:s.a??0, b=key==='b'?n:s.b??track.duration;
    if (!Number.isFinite(n)||a<0||b>track.duration||b-a<.1) {
      input.value=s[key]==null?'':time(s[key],2);status('Enter a start before the end, within the song.');return;
    }
    status('');select(a,b);input.value=time(s[key],2);
  };
}
document.addEventListener('keydown',e=>{
  if(e.key==='Escape'){e.preventDefault();backToLibrary();return;}
  if ($('practice').hidden || !s || e.altKey||e.ctrlKey||e.metaKey || e.target.matches('input:not([type=range]),textarea,[contenteditable=true]'))return;
  if(e.code==='Space'){e.preventDefault();if(!e.repeat)$('play').click();}
  else if(!e.target.matches('input[type=range]') && ['ArrowLeft','ArrowRight'].includes(e.key)) {
    e.preventDefault();nudge(e.key==='ArrowLeft'?-1:1);
  }
});
const request = new AbortController();
window.addEventListener('pagehide', () => { request.abort(); closeSong(); });
window.addEventListener('pageshow', e => { if (e.persisted) location.reload(); });
$('retry').onclick = () => location.reload();

async function openSong() {
  if (youtube && !/^[A-Za-z0-9_-]{11}$/.test(id)) throw Error('Invalid YouTube video ID.');
  if (!id) throw Error('Choose Learn song from a library track.');
  const res = await fetch(youtube ? source+'/info' : '/api/library/getSong?' + new URLSearchParams({id}), {signal:request.signal});
  if (res.status === 401) throw Error('Sign in to We4zlMusic, then open Learn song again.');
  if (!res.ok) throw Error(youtube ? 'This YouTube video is unavailable.' : 'Could not load this track from your library.');
  const {song} = await res.json();
  if (!song || String(song.id) !== id) throw Error('This track is unavailable.');
  track = song;
  $('title').textContent = track.title;
  $('artist').textContent = track.artist;
  $('album').textContent = [track.album,track.year].filter(Boolean).join('  ·  ');
  $('art').onerror = () => { $('art').onerror=null; $('art').src='/appicon.png'; };
  $('art').src = youtube ? source+'/cover' : track.coverArt ? '/api/media/cover?' + new URLSearchParams({id:track.coverArt}) : '/appicon.png';
  $('art').alt = track.album ? track.album+' album cover' : '';
  document.title = track.title+' · Learn song · We4zlMusic';
  if (youtube) {
    const link = document.createElement('a');
    link.href = 'https://www.youtube.com/watch?v='+id;
    link.target = '_blank'; link.rel = 'noopener noreferrer'; link.textContent = 'Watch on YouTube ↗';
    $('album').replaceChildren(link);
    $('art').alt = track.title+' video thumbnail';
    track.youtube = true;
  }
  audio = new PracticeAudio(track,tick,session?.volume ?? .7);
  status('Opening '+track.title+' and reading its waveform…');
  await audio.prepare();
  request.signal.throwIfAborted();
  s.position = clamp(s.position,0,track.duration);
  if (s.b > track.duration) { s.a=null; s.b=null; s.loop=false; }
  $('duration').textContent = time(Math.floor(track.duration));
  $('practice').hidden=false;
  wave.set(track,s); render(); status('');
  bindPin($('pin'), {source:youtube?'youtube':'library',id,title:track.title,artist:track.artist,coverArt:track.coverArt || ''},
    text=>{ $('pin-status').textContent=text; });
  $('play').focus({preventScroll:true});
}
openSong().catch(err => {
  if (request.signal.aborted) return;
  status(err.message || 'Could not open the practice desk.');
  $('retry').hidden=false;
});
