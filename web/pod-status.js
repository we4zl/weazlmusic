import {refreshPodLibrary} from './pod-library.js';
import {state, $, esc, duration} from './state.js';
import {flightAPI, flightIdentity, selectedPod, choosePod} from './flight-api.js';
import {uuid} from './device.js';

import {podLibraryBookmark} from "./player.js";
let writer, sent, sending, changing, clock, sequence=0, checkpointFailed=false;
let status, failed, timer, controller, generation = 0, refreshing;
const when = (value, zone) => new Date(value).toLocaleString(undefined,
  {month:'short',day:'numeric',hour:'numeric',minute:'2-digit',timeZone:zone,timeZoneName:'short'});
const fresh = report => report && Date.now() - Date.parse(report.observedAt) < 150000;
const mib = size => (size / 1048576).toLocaleString(undefined,{maximumFractionDigits:1}) + ' MiB';

// Early-morning recordings belong to the night that began the previous evening.
function recordingLabel(value, zone, upcoming, now=new Date()) {
  const date=new Date(value);
  const parts=new Intl.DateTimeFormat('en-US',{timeZone:zone,year:'numeric',month:'numeric',day:'numeric',hour:'numeric',hourCycle:'h23'});
  const local=d=>Object.fromEntries(parts.formatToParts(d).map(p=>[p.type,Number(p.value)]));
  const day=p=>Date.UTC(p.year,p.month-1,p.day)/86400000;
  const start=local(date), today=local(now), delta=day(start)-day(today);
  const shortDate=date.toLocaleDateString(undefined,{timeZone:zone,month:'short',day:'numeric',...(start.year!==today.year && {year:'numeric'})});
  if (!upcoming) {
    if ((delta===0 && start.hour<6) || (delta===-1 && start.hour>=18)) return 'Last night';
    return delta===0 ? 'Today' : delta===-1 ? 'Yesterday' : shortDate;
  }
  const tonight=(delta===1 && start.hour<6) || (delta===0 && (start.hour>=18 || start.hour<6));
  const label=tonight ? 'tonight' : delta===0 ? 'today' : delta===1 ? 'tomorrow' : shortDate;
  const time=date.toLocaleTimeString('en-US',{timeZone:zone,hour:'numeric',minute:'2-digit',hour12:true}).replace(/\s/g,'');
  return label+' at '+time;
}

function reportLine(report, radio) {
  if (!report) return '';
  const phases = {ejected:'Pod safely disconnected', 'h2-control':'H2 connected · USB card transfer unavailable',waiting:'Waiting for a mounted pod SD card',checking:'Checking the SD card',
    'no-edition':'SD card mounted · waiting for a recording',preparing:'Preparing the sync',
    music:'Checking the desktop queue',shelves:'Syncing My WAR3Z',radio:'Verifying radio audio',indexing:'Preparing playback clips and artwork',
    failed:radio?'Radio sync needs attention':'Music pack needs attention',
    ready:radio?'Radio edition verified on card':'Queue ready on the pod'};
  const transfer = ['music','shelves','radio'].includes(report.phase) && report.total > 0;
  const units = n => report.phase === 'radio' ? mib(n) : n.toLocaleString();
  const progress = transfer ? `<progress aria-label="${phases[report.phase]}" max="${report.total}" value="${report.done}"></progress><small>${units(report.done)} of ${units(report.total)}${report.phase === 'radio'?'':' tracks'} verified</small>` : '';
  const selections = !radio && report.selections?.length ? `<small>${report.phase === 'ready' ? 'Added to the pod' : 'Selected for this sync'}</small><ul class="pod-sync-items">${report.selections.map(item => `<li>${esc(item.name)} · ${item.tracks.toLocaleString()} ${item.tracks === 1 ? 'track' : 'tracks'}</li>`).join('')}</ul>` : '';
  const active = !radio && report.active?.length ? `<small>In progress</small><ul class="pod-sync-items">${report.active.map(title => `<li>${esc(title)}</li>`).join('')}</ul>` : '';
  const title = radio ? report.name || report.title : '';
  return `<strong>${fresh(report)?'':'Last report · '}${esc(phases[report.phase] || 'Dock report')}</strong>${title ? `<small>${esc(title)}</small>` : ''}${report.message ? (report.phase==='failed' ? `<details><summary>Technical details</summary><code>${esc(report.message)}</code></details>` : `<small>${esc(report.message)}</small>`) : ''}${progress}${selections}${active}<small>${esc(when(report.observedAt))}</small>`;
}

function queueStatus(music) {
  if (status?.dock?.phase === 'ejected' && !(Date.parse(music?.latest?.observedAt) > Date.parse(status.dock.observedAt)))
    return 'Pod safely disconnected. Sync resumes on the next dock.';
  if (fresh(status?.dock) && status.dock.phase === 'h2-control') return 'The H2 is connected. This firmware supports playback controls over USB. Queue sync needs writable card access.';
  if (status?.musicMatch) return '<strong>Queue, bookmark and artwork match the player.</strong>';
  const report=music?.latest;
  const book=podLibraryBookmark();
  let matches=false;
  if (report?.queueKey && book) {
    const ids=[book.item,...state.queue.filter(t=>!t.url)].map(t=>t.id).join('\0');
    let hash=2166136261;
    for (const byte of new TextEncoder().encode(ids)) hash=Math.imul(hash^byte,16777619)>>>0;
    matches=hash.toString(16)===report.queueKey;
    if (!matches && status?.writerActive)
      return '<strong>Queue changed · waiting for the dock</strong>'+ (report.phase==='ready'?'':reportLine(report,false));
  }
  if(report?.phase==='ready') {
    return matches ? '<strong>Queue ready on the pod</strong>' :
      `<strong>Verified on the pod</strong><small>${esc(report.title || 'Music library')} · ${report.queueTracks} tracks</small>`;
  }
  if(report) return reportLine(report,false);
  if(!status) return failed ? 'Queue sync status unavailable.' : 'Checking queue sync…';
  if(status.following) return 'Waiting for the dock to pick up your queue.';
  return status.paired ? 'Choose the browser whose listening queue the pod should follow.' : 'No paired music dock for this library.';
}

function progressBars(sync, activity, stopped, completed) {
  const earlier = status?.music?.latest;
  const old = activity || (stopped && earlier ? earlier : null);
  const stage = sync ? sync.stage : old?.lastStage || old?.phase;
  const name = {music:'Copying music', shelves:'Syncing My WAR3Z', radio:'Verifying Flight Recorder', 'radio-download':'Downloading Flight Recorder',
    checking:'Checking the card', preparing:'Preparing the sync', indexing:'Publishing the catalog', acknowledge:'Confirming delivery'}[stage];
  const amount = (done, total, cap = 100) => total > 0 ? Math.min(cap, Math.floor(100 * done / total)) : null;
  const now = sync ? amount(sync.stageDone,sync.stageTotal) : old ? amount(old.done,old.total) : completed ? 100 : null;
  const overall = completed ? 100 : sync ? amount(sync.done,sync.total,99) : amount(old?.overallDone || 0,old?.overallTotal,99);
  const title = stopped || completed ? 'Last sync stage' : 'Currently syncing';
  const item = sync?.item || old?.active?.[0] || old?.name;
  const bar = (label, value, detail, color) => `<div class="pod-meter pod-meter-${color}">
    <div><b>${label}</b>${value == null ? '' : `<strong>${value}%</strong>`}</div>
    <progress max="100" ${value == null ? (stopped ? 'value="0"' : '') : `value="${value}"`} aria-label="${label}"></progress>
    <small>${esc(detail)}</small></div>`;
  return bar(title,now,completed ? 'Files verified' : [name,item].filter(Boolean).join(' · ') || (stopped?'Waiting for a current dock report':'Planning sync'),'stage') +
    bar('Overall sync progress',overall,completed ? 'Verified publication and delivery confirmed' : stopped ? 'Last confirmed progress' : overall == null ? 'Planning sync' : 'Copy, verification and publication', 'overall');
}

export function drawPodStatus() {
  const nav = $('#pod-nav-status');
  const dock = status?.dock, music = status?.music, last = music?.ready;
  const activity = [music?.latest, dock].filter(r=>fresh(r) && ['preparing','music','shelves','indexing','radio'].includes(r.phase))
    .sort((a,b)=>Date.parse(b.observedAt)-Date.parse(a.observedAt))[0];
  const disconnected = ['waiting','ejected','h2-control'].includes(dock?.phase) && !(Date.parse(music?.latest?.observedAt) > Date.parse(dock?.observedAt));
  const radioMatches=fresh(dock) && (status?.edition
    ? dock.phase==='ready' && !!status.edition.hash && dock.hash===status.edition.hash
    : dock.phase==='no-edition');
  const synced=!!status?.musicMatch && radioMatches && !failed && !checkpointFailed &&
    !activity && !disconnected;
  nav.classList.toggle('pod-synced',synced);
  const problem = !disconnected && (status?.verification?.state==='failed' || (!status?.musicMatch && music?.latest?.phase==='failed') || dock?.phase==='failed');
  const navLabel = synced ? 'Synced' : activity && !disconnected ? (activity.phase === 'radio' ? 'Radio sync' : 'Syncing') : problem ? 'Needs attention' :
    dock?.phase === 'ejected' ? 'Disconnected' : fresh(dock) && dock.phase === 'h2-control' ? 'H2 connected' : fresh(dock) && dock.phase === 'waiting' ? 'No SD mount' : fresh(dock) ? 'Docked' : '';
  nav.textContent = failed ? '' : navLabel;
  const queuePanel=$('#list-queue-sync');
  if(queuePanel){queuePanel.hidden=!status?.paired; if(!queuePanel.hidden)queuePanel.innerHTML='<small>We4zlP0D</small>'+queueStatus(music);}
  if (!$('#pod-dock')) return;
  const write = (id, html) => {const el=$(id);if(el._podHTML!==html){el.innerHTML=html;el._podHTML=html;}};
  const selector=$('#pod-device');
  if(selector){
    const devices = status?.devices || [];
    const player = devices.find(device => device.id === selectedPod());
    const original = status?.legacyDock ? '<option value="">Original dock</option>' : '';
    write('#pod-device', original + devices.map(p=>`<option value="${esc(p.id)}">${esc(p.name)}</option>`).join(''));
    selector.value = selectedPod();
    selector.disabled = !selector.options.length;
    write('#pod-player-name', esc(player?.name || (original ? 'Original dock' : status ? 'No paired players' : 'We4zlP0D')));
    $('#pod-rename').disabled = !player;
  }
  const empty = failed ? 'Dock status unavailable. Retrying…' : status ? 'No dock report yet.' : 'Checking dock…';
  const signal=$('.pod-signal');
  const latest = [music?.latest,dock].filter(Boolean).sort((a,b)=>Date.parse(b.observedAt)-Date.parse(a.observedAt))[0];
  // Combined workers send both a run checkpoint and supplementary legacy receipts.
  // A new independent transfer or departure supersedes a previous run.
  const run = status?.sync;
  const later = latest && run && Date.parse(latest.observedAt) > Date.parse(run.observedAt);
  const companionUpdate = later && !latest.run && run.state === 'active' && fresh(run) &&
    !['waiting','ejected','h2-control','failed'].includes(latest.phase) &&
    Date.parse(latest.observedAt) - Date.parse(run.observedAt) < 15000;
  const sync = !later || companionUpdate ? run : null;
  const pending = status?.pendingChanges > 0;
  const mediaFailure = sync ? sync.message || '' : latest?.message || '';
  const readOnly = /read.only|EROFS/i.test(mediaFailure);
  const full = /no space|insufficient space|card is full|ENOSPC/i.test(mediaFailure);
  const failure = (sync ? sync.state === 'failed' : problem) || readOnly || full;
  const stale = failed || !!(sync || latest) && !fresh(sync || latest);
  const ejected = sync?.state === 'ejected' || disconnected && dock?.phase === 'ejected';
  const finished = !pending && !failure && !stale && !ejected && (sync ? sync.state === 'ready' : synced);
  const active = !failure && !stale && !disconnected && !ejected && (sync?.state === 'active' || activity);
  signal.dataset.tone = failure ? 'error' : ejected || finished ? 'ready' : active ? 'active' : 'idle';
  write('#pod-dock',esc(ejected ? 'Safe to unplug' : stale ? 'Dock status unknown' :
    readOnly ? 'Sync stopped · card is read-only' : full ? 'Sync stopped · card is full' :
    failure ? 'Sync needs attention' : finished ? 'Ready to eject' : active ? 'Syncing' : pending ? 'Music queued' : navLabel || empty));
  write('#pod-progress', !active && !failure && !stale && !finished
    ? (pending ? '<p>Music is queued for the next dock check.</p>' : '<p>Connect this player to sync its queue and nightly stash.</p>')
    : progressBars(sync, failure || stale ? latest : activity, stale || failure, finished));
  const copiedRadio=status?.lastRadio;
  const sameRadio=!!copiedRadio?.hash && copiedRadio.hash===status?.edition?.hash;
  $('.pod-stats').hidden=!last && !copiedRadio && sync?.freeBytes == null;
  write('#pod-tracks',last ? esc(last.queueTracks)+' tracks' : '—');
  const space = bytes => (bytes / 1e9).toLocaleString(undefined,{maximumFractionDigits:1}) + ' GB';
  const free = sync?.freeBytes ?? last?.freeBytes;
  write('#pod-space',free != null ? space(free) + (sync?.capacityBytes ? ' of ' + space(sync.capacityBytes) : '') : '—');
  write('#pod-pending',status?.pendingChanges != null ? String(status.pendingChanges) : '—');
  $('#pod-follow').hidden=!status?.paired || status.writerActive;
  $('#pod-follow').textContent=status?.following ? 'Follow this tab' : 'Follow this browser';
  $('#pod-stop-follow').hidden=!status?.writerActive;
  $('#pod-manage-stop').hidden=!status?.following || status.writerActive;
  $('#pod-listening-status').textContent = status?.following && checkpointFailed ?
    (status.writerActive ? 'Bookmark update failed. The dock still has the last saved position.' :
      'This tab could not take over. Choose Follow this tab to try again.') :
    status?.writerActive ? 'Following playback in this tab.' :
    status?.following ? 'Play here or choose Follow this tab to update the bookmark.' :
    status?.followingStopped ? 'Following stopped. The dock keeps the last saved bookmark.' : '';
  const detail = sync?.state === 'failed' ? `<strong>Sync stopped</strong><small>${esc(when(sync.observedAt))}</small>
    <details><summary>Technical details</summary><code>${esc(sync.message || 'The dock stopped before completing the catalog.')}</code></details>` :
    activity && !disconnected ? reportLine(activity,activity===dock) :
    !disconnected && dock?.phase==='failed' ? reportLine(dock,true) :
    status?.verification?.state==='failed' && !disconnected ? 'Card verification failed. Open Manage players to review and retry.' : queueStatus(music);
  write('#pod-music-status',detail);
  const verification=status?.verification;
  $('#pod-verify').hidden=!selectedPod() || !status?.supportsCardVerification;
  $('#pod-verify').disabled=verification?.state==='queued';
  $('#pod-verify-status').textContent=({queued:'Verification requested for the next dock check.',verified:'Card verification passed.',failed:verification?.message || 'Card verification failed.'})[verification?.state] || '';
  $('#pod-receipt').hidden=!last;
  write('#pod-confirmed',last ? ` ${esc(last.title)} at ${duration(last.positionMs/1000)} · ${last.queueTracks} tracks · ${esc(when(last.observedAt))}${last.selections?.length ? '<ul class="pod-sync-items">'+last.selections.map(item=>`<li>${esc(item.name)} · ${item.tracks} tracks</li>`).join('')+'</ul>' : ''}` : '');
  const radio=status?.edition, schedule=status?.schedule;
  const verifiedDate = copiedRadio?.startsAt || (sameRadio ? radio?.startsAt : copiedRadio?.verifiedAt);
  const native = status?.nativeRadio;
  const partial = native?.playableMs > 0 && native.playableMs < native.timelineMs;
  const nativeSummary = native?.playableMs > 0
    ? '· '+esc(when(native.startsAt,schedule?.zone))+' · '+esc(duration(native.playableMs/1000))+' ready' : '';
  const prior = partial && verifiedDate && Date.parse(verifiedDate) < Date.parse(native.startsAt)
    ? '<small>Previous complete stash · '+esc(when(verifiedDate,schedule?.zone))+'</small>' : '';
  write('#pod-card-edition',nativeSummary ? nativeSummary+prior :
    verifiedDate ? '· '+esc(when(verifiedDate,schedule?.zone)) : '· No verified stash yet');
  write('#pod-edition',radio ? `<strong>${esc(recordingLabel(radio.startsAt,schedule?.zone,false))} – ${esc(radio.stations)} ${radio.stations===1?'station':'stations'}</strong><small>${esc((radio.stationNames || []).filter(Boolean).join(' · '))}</small>`
    : failed ? 'Recording status unavailable.' : status ? 'No recording yet.' : 'Checking recordings…');
  write('#pod-schedule',schedule ? 'Next recording '+esc(recordingLabel(schedule.startsAt,schedule.zone,true)) : '');
  const returned = status?.returnedBookmark;
  $('#pod-returned').hidden = !returned;
  write('#pod-returned',returned ? `<strong>New bookmark from ${esc($('#pod-player-name').textContent)}</strong>
  <button class="secondary" data-return-id="${esc(returned.id)}" data-return-track="${esc(returned.trackId)}" data-return-ms="${returned.positionMs}">Continue ${esc(returned.title || returned.trackId)} at ${duration(returned.positionMs/1000)}</button>` : '');
  $('#pod-refresh-note').textContent = ejected ? 'The dock confirmed ejection.' :
    stale ? 'Showing the last report. Check the dock before unplugging.' :
    readOnly ? 'Use the dock menu to eject safely before checking the card.' :
    full ? 'Free space on the card before retrying.' : finished ? 'Choose Safe eject in the dock menu.' :
    active ? 'Keep connected while the dock writes and verifies.' : '';
}

function refresh(allowHidden=false) {
  if (!state.user || (!allowHidden && document.hidden)) return;
  if (refreshing) return refreshing;
  const gen=generation, identity=flightIdentity(), pod=selectedPod();
  const current=()=>gen===generation && identity===flightIdentity() && pod===selectedPod();
  controller=new AbortController();
  refreshing=flightAPI('portable/status','GET',undefined,undefined,controller.signal,writer)
    .then(({data})=>{
      if (!current()) return;
      if (!pod && !data.legacyDock && data.devices?.length) {
        choosePod(data.devices[0].id);
        startPodStatus();
        return;
      }
      readStatus(data); failed=false; refreshPodLibrary();
    })
    .catch(error=>{
      if (!current()) return;
      if (pod && error.code==='unknown_player') {
        choosePod('');
        startPodStatus();
        return;
      }
      failed=true;
    })
    .finally(()=>{if(gen===generation){refreshing=null;drawPodStatus();}});
  return refreshing;
}
export function stopPodStatus() {
  clearInterval(clock); generation++; controller?.abort(); clearInterval(timer);
  writer=sent=sending=changing=status=refreshing=null;
  sequence=0; checkpointFailed=failed=false;
  $('#pod-nav-status').textContent='';
}
export function startPodStatus() {
  stopPodStatus(); writer=uuid();
  drawPodStatus();
  refresh(); timer=setInterval(refresh,5000); clock=setInterval(checkpoint,5000);
}
document.addEventListener('visibilitychange',()=>{if(!document.hidden)refresh();});

function readStatus(next, partial=false) {
  if (next.writerGeneration < status?.writerGeneration) return;
  if (next.writerGeneration !== status?.writerGeneration) {
    sent=null; sequence=0; checkpointFailed=false;
  }
  status=partial ? {...status,...next} : next;
}

async function changeWriter(action) {
  const gen=generation;
  if (changing) {
    if (action==='claim') return changing;
    await changing.catch(()=>{});
    if(gen!==generation || (action==='stop' && !status?.following)) return;
  }
  const request=flightAPI('portable/source','PUT',{action,writer,generation:status.writerGeneration});
  changing=request;
  try {
    const response=await request;
    if(gen!==generation) return;
    readStatus(response.data,true);
    drawPodStatus();
    if(response.data.writerActive) await checkpoint();
  } catch (error) {
    if(gen===generation) await refresh();
    throw error;
  } finally {
    if(changing===request) changing=null;
  }
}

export function followPodBrowser() {
  if (status?.paired) return changeWriter(status.following ? 'claim' : 'follow');
}
export function stopFollowingPod() {
  if (status?.following) return changeWriter('stop');
}
export async function podPlaybackIntent() {
  const gen=generation;
  // Another tab can take over between status polls. An explicit play action
  // uses the current generation so it can take ownership back immediately.
  if (!status || status.paired) await refresh(true);
  if (gen!==generation) return;
  if (!status?.following) return;
  if (status.writerActive) { void checkpoint(); return; }
  void changeWriter('claim').catch(() => {
    if(gen===generation) {
      checkpointFailed=true;
      drawPodStatus();
    }
  });
}

async function checkpoint() {
  if (!status?.writerActive || !state.user) return;
  const version=status.writerGeneration;
  if (sending?.version===version) return;
  const book=podLibraryBookmark();
  if(!book) return;
  const body={current:{...book.item,position:Math.floor(book.seconds)},queue:state.queue.filter(t=>!t.url)};
  const key=JSON.stringify(body);
  if(key===sent) return;
  const gen=generation;
  const request={version};
  sending=request;
  const current=()=>gen===generation && version===status?.writerGeneration && status.writerActive;
  try {
    await flightAPI('portable/checkpoint','PUT',{...body,writer,generation:version,sequence:++sequence});
    if(current()){sent=key;checkpointFailed=false;}
  } catch (error) {
    if(current()){
      checkpointFailed=true;
      if(error.code==='pod_writer_changed') {
        status={...status,writerActive:false};
        void refresh();
      }
    }
  } finally {
    if(sending===request) sending=null;
    if(gen===generation) drawPodStatus();
  }
}

document.addEventListener('change',event=>{
  if(event.target.id==='pod-device'){
    choosePod(event.target.value);
    $('#pod-pair-result').textContent='';
    startPodStatus();
  }
});
document.addEventListener('submit',async event=>{
  if(event.target.id!=='pod-device-form')return;
  event.preventDefault();
  const output=$('#pod-pair-result'), add=event.submitter?.value!=='rename', identity=flightIdentity(), pod=selectedPod();
  try{
    const {data}=await flightAPI('portable/devices',add?'POST':'PATCH',{name:event.target.elements.name.value});
    if (!output.isConnected || identity!==flightIdentity() || selectedPod()!==pod) return;
    choosePod(data.device.id);
    output.textContent=add?`Run python3 companion/pair_pod.py with the mounted card path and enter this private pairing key: ${data.pairingKey}`:'Name saved. The dock will update the player.';
    startPodStatus();
  }catch(error){output.textContent=error.message;}
});

document.addEventListener('click',async event=>{
  if(event.target.id!=='pod-verify')return;
  const button=event.target, pod=selectedPod();
  button.disabled=true;
  try {await flightAPI('portable/verify','POST',{});await refresh(true);}
  catch(error){if(selectedPod()===pod && button.isConnected){$('#pod-verify-status').textContent=error.message;button.disabled=false;}}
});
