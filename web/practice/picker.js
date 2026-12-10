import {practicePins,queueCover} from './pins.js';
const $ = id => document.getElementById(id);
const session = window.frameElement?.practiceSession;
function leave() {
  if (session?.back) session.back();
  else if (parent !== window) parent.postMessage('weazl-practice-close',location.origin);
  else location.replace('/');
}
$('leave').onclick=leave;
document.addEventListener('keydown',e=>{if(e.key==='Escape'){e.preventDefault();leave();}});
function openSong(key,id) {
  if (session?.openSong) session.openSong(key,id);
  else {
    const url='./desk.html?'+new URLSearchParams({[key]:id,picker:'1'});
    if (parent === window) location.assign(url);
    else location.replace(url);
  }
}
$('video-form').onsubmit=e=>{
  e.preventDefault();
  const u = new URL($('video').value);
  const host = u.hostname.toLowerCase();
  let id;
  if (u.protocol==='https:' && !u.username && !u.password && !u.port) {
    if (host==='youtu.be') id=u.pathname.slice(1);
    else if (['youtube.com','www.youtube.com','m.youtube.com','music.youtube.com'].includes(host)) {
      if (u.pathname==='/watch') id=u.searchParams.get('v');
      else id=/^\/(?:shorts|embed|live)\/([A-Za-z0-9_-]{11})\/?$/.exec(u.pathname)?.[1];
    }
  }
  if (!id || !/^[A-Za-z0-9_-]{11}$/.test(id)) {
    $('video-status').textContent='Paste an HTTPS YouTube link that opens one video.';return;
  }
  openSong('yt',id);
};
let request, searchTimer;
function cancelSearch() {
  clearTimeout(searchTimer);
  request?.abort();
}
$('search').oninput=()=>{
  if (session?.picker) session.picker.search=$('search').value;
  cancelSearch();
  $('songs').replaceChildren(); $('search-status').textContent='';
  if ($('search').value.trim()) searchTimer=setTimeout(search,180);
};
$('search-form').onsubmit=e=>{e.preventDefault();cancelSearch();search();};
async function search() {
  const current = request = new AbortController();
  const query=$('search').value.trim();
  $('songs').replaceChildren();
  if(!query){$('search-status').textContent='Enter a song or artist.';return;}
  $('search-status').textContent='Searching…';
  try {
    const res=await fetch('/api/library/search3?'+new URLSearchParams({query,songCount:60,artistCount:0,albumCount:0}),{signal:current.signal});
    if(!res.ok)throw Error(res.status===401?'Sign in again to search your library.':'Library search failed. Please try again.');
    const songs=(await res.json()).searchResult3?.song || [];
    current.signal.throwIfAborted();
    $('search-status').textContent=songs.length?'':'No matching songs.';
    for(const t of songs){
      const row=document.createElement('article');row.className='song';
      row.innerHTML='<button class="open"><img alt="" loading="lazy"><span><strong></strong><small></small></span></button>';
      row.querySelector('img').src=t.coverArt?'/api/media/cover?'+new URLSearchParams({id:t.coverArt}):'/appicon.png';
      row.querySelector('strong').textContent=t.title;
      row.querySelector('small').textContent=[t.artist,t.album].filter(Boolean).join(' · ');
      row.querySelector('button').onclick=()=>openSong('id',t.id);
      $('songs').append(row);
    }
  }catch(err){if(!current.signal.aborted)$('search-status').textContent=err.message;}
};
if (session?.picker) {
  $('search').value=session.picker.search || '';
  $('video').value=session.picker.video || '';
  $('video').oninput=()=>{session.picker.video=$('video').value;};
  if ($('search').value.trim()) search();
}
window.addEventListener('pagehide',cancelSearch);

function renderPins(items) {
  const box=$('pins'); box.replaceChildren();
  $('pin-status').textContent=items.length?'':'Pin a library song or YouTube video from its practice desk.';
  for(const item of items) {
    const row=document.createElement('article');row.className='song queue-row';
    row.innerHTML='<button class="open"><img alt="" loading="lazy"><span><strong></strong><small></small></span></button><button class="unpin">Unpin</button>';
    row.querySelector('img').src=queueCover(item);
    row.querySelector('strong').textContent=item.title;
    row.querySelector('small').textContent=[item.artist,item.source==='youtube'?'YouTube':'Library'].filter(Boolean).join(' · ');
    row.querySelector('.open').onclick=()=>openSong(item.source==='youtube'?'yt':'id',item.id);
    const remove=row.querySelector('.unpin');
    remove.setAttribute('aria-label','Unpin '+item.title);
    remove.onclick=async()=>{
      box.inert=true;
      try{renderPins(await practicePins('DELETE',{source:item.source,id:item.id}));}
      catch(err){$('pin-status').textContent=err.message;}
      finally{box.inert=false;}
    };
    box.append(row);
  }
}
practicePins().then(renderPins).catch(err=>{ $('pin-status').textContent=err.message; });
