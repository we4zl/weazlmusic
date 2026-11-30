import {flightAPI} from './flight-api.js';
import {radioDirectory} from './radio-directory.js';
import {state, $, esc, track} from './state.js';
import {api, library} from './api.js';
import {renderMain, renderPlayer} from './render.js';
import {renderFlightRecorder,closeFlightRecorder} from './flight-recorder.js';
let requestID = 0, controller;
export function cancelNavigation() { requestID++; controller?.abort(); }
export async function refreshPlaylists() {
  const data = await library('getPlaylists');
  state.playlists = data.playlists?.playlist || [];

}
export async function navigate(view = state.view, query = '', more = false) {
  closeFlightRecorder();
 if(view==='flight-recorder'&&!query){cancelNavigation();$('#search').value='';state.view=view;state.query='';state.loading=false;state.error='';renderMain();await renderFlightRecorder();return;}
 controller?.abort(); controller = new AbortController();
  const id = ++requestID, signal = controller.signal;
  state.view = view; state.query = query; state.loading = true; state.error = '';
  if (!query) $('#search').value = '';
  renderMain();
  try {
    let apply = () => {};
    if (query) {
      const data = await library('search3',{query,songCount:100,albumCount:40,artistCount:0},signal);
      apply = () => {state.tracks = (data.searchResult3?.song || []).map(track);state.albums = data.searchResult3?.album || [];};
    } else if (view === 'songs' || view === 'artists') {
      const cursor=more ? state.browseCursor : '';
      const data=await flightAPI('library/'+(view==='songs'?'tracks':'artists')+'?'+new URLSearchParams({limit:100,...(cursor?{cursor}:{})}), 'GET',undefined,undefined,signal);
      apply=()=>{
        const rows=view==='songs'?data.data.map(t=>track({...t,duration:t.durationMs/1000,coverArt:t.coverId})):data.data;
        const key=view==='songs'?'tracks':'artists';
        state[key]=more?[...state[key],...rows]:rows;
        state.browseCursor=data.nextCursor || '';state.more=!!data.nextCursor;
      };
    } else if (view === 'artist') {
      const {data}=await flightAPI('library/artists/'+encodeURIComponent(state.artist.id),'GET',undefined,undefined,signal);
      apply=()=>{state.artist=data;state.albums=(data.albums||[]).map(a=>({...a,coverArt:a.coverId}));};
    } else if (view === 'we4zlp0d') {
      try {
        const data=await library('getAlbumList2',{type:'newest',size:12},signal);
        apply=()=>{state.albums=(data.albumList2?.album || []).slice(0,12);state.podAlbumsError=false;};
      } catch (error) {
        if (signal.aborted) throw error;
        apply=()=>{state.albums=[];state.podAlbumsError=true;};
      }
    } else if (view === 'home' || view === 'albums') {
      const offset = more ? state.offset + 40 : 0;
      const [data, stars] = await Promise.all([
        library('getAlbumList2',{type:'newest',size:view === 'home' ? 16 : 40,offset},signal),
        view === 'home' ? library('getStarred2',{},signal) : Promise.resolve(null),
      ]);
      apply = () => {
        const rows = data.albumList2?.album || [];
        state.albums = more ? [...state.albums,...rows] : rows;
        state.more = rows.length === 40; state.offset = offset;
        if (stars) {state.tracks = (stars.starred2?.song || []).slice(0,6).map(track);state.favorites = new Set((stars.starred2?.song || []).map(t => t.id));}
      };
    } else if (view === 'album') {
      const data = await library('getAlbum',{id:state.album.id},signal);
      apply = () => {state.album = data.album;state.tracks = (data.album?.song || []).map(track);};
    } else if (view === 'favorites') {
      const data = await library('getStarred2',{},signal);
      apply = () => {state.tracks = (data.starred2?.song || []).map(track);state.favorites = new Set(state.tracks.map(t => t.id));};
    } else if (view === 'playlists') {
      await refreshPlaylists();
    } else if (view === 'playlist') {
      const data = await library('getPlaylist',{id:state.playlist.id},signal);
      apply = () => {state.playlist = data.playlist;state.tracks = (data.playlist?.entry || []).map(track);};
    } else if (view === 'radio' && ['SomaFM','Xiph'].includes(state.radioTab)) {
      const page = await radioDirectory(state.radioTab, state.directoryQuery || '', signal, more ? state.directoryCursor : '');
      apply = () => {
        state.directory = more ? [...state.directory, ...page.data] : page.data;
        state.directoryCursor = page.nextCursor;
      };
    }
    if (id !== requestID) return;
    apply();
  } catch (error) { if (id !== requestID || error.name === 'AbortError') return; state.error = error.message; }
  if (id !== requestID) return;
  state.loading = false; renderMain(); renderPlayer();
}
