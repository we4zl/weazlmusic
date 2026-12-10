import Stretch from './vendor/SignalsmithStretch.js';
Stretch.moduleUrl = new URL('./vendor/SignalsmithStretch.js', import.meta.url).href;

export function vocalStage(context, source) {
  // Equalize the stereo mid channel. The side signal bypasses the vocal cuts.
  const split = context.createChannelSplitter(2);
  const mid = context.createGain();
  mid.gain.value = 0.5;
  const inverse = context.createGain();
  inverse.gain.value = -1;
  source.connect(split);
  split.connect(mid, 0);
  split.connect(mid, 1);
  mid.connect(inverse);
  const merge = context.createChannelMerger(2);
  let filtered = mid;
  const bands = [380, 1300, 3500].map(frequency => {
    const eq = context.createBiquadFilter();
    eq.type = 'peaking';
    eq.frequency.value = frequency;
    eq.Q.value = 0.65;
    filtered.connect(eq);
    filtered = eq;
    return eq;
  });
  for (let ch = 0; ch < 2; ch++) {
    split.connect(merge, ch, ch);
    inverse.connect(merge, 0, ch);
    filtered.connect(merge, 0, ch);
  }
  return {
    output:merge,
    amount(percent) {
      for (const eq of bands) eq.gain.setTargetAtTime(-20 * percent / 100, context.currentTime, 0.015);
    }
  };
}

export class PracticeAudio {
  constructor(track, onTick, volume) {
    this.track = track;
    this.onTick = onTick;
    this.volume = volume;
    this.request = new AbortController();
  }
  async prepare() {
    if (!window.isSecureContext || !window.AudioWorkletNode) {
      throw Error('Open We4zlMusic over HTTPS or localhost to use practice playback.');
    }
    // Keep the decoded stereo buffer bounded on long recordings.
    const sampleRate = this.track.youtube || Number(this.track.duration) > 600 ? 24000 : 44100;
    const maxFrames = 32 * 1024 * 1024;
    if (this.track.duration * sampleRate > maxFrames) throw Error('This recording is too long to open in the practice desk.');
    const res = this.track.youtube
      ? await fetch('/api/practice/youtube/'+encodeURIComponent(this.track.id)+'/audio', {method:'POST', headers:{'X-Weazl-Request':'1'}, signal:this.request.signal})
      : await fetch('/api/media/stream?' + new URLSearchParams({id:this.track.id}), {signal:this.request.signal});
    if (!res.ok && this.track.youtube) {
      const error = await res.json().catch(()=>({}));
      throw Error(error.error || 'Could not import this video.');
    }
    if (!res.ok) throw Error(res.status === 401 ? 'Sign in again to open this recording.' : 'Could not load this library recording.');
    if (Number(res.headers.get('Content-Length')) > 192 * 1024 * 1024) {
      this.request.abort();
      throw Error('This recording is too large to open in the practice desk.');
    }
    const encoded = await res.arrayBuffer();
    this.request.signal.throwIfAborted();
    const decoder = new OfflineAudioContext(2,1,sampleRate);
    const buffer = await decoder.decodeAudioData(encoded);
    this.request.signal.throwIfAborted();
    if (!buffer.length || buffer.length > maxFrames) throw Error('The decoded recording is empty or too long for this browser.');
    this.decoded = buffer;
    this.track.duration = buffer.duration;
    const peaks = new Uint8Array(Math.min(8000, buffer.length));
    for (let ch=0; ch<Math.min(2,buffer.numberOfChannels); ch++) {
      const samples = buffer.getChannelData(ch);
      for (let bin=0; bin<peaks.length; bin++) {
        const end = Math.floor((bin+1)*samples.length/peaks.length);
        let peak = peaks[bin]/255;
        for (let i=Math.floor(bin*samples.length/peaks.length); i<end; i++) peak = Math.max(peak,Math.abs(samples[i]));
        peaks[bin] = Math.min(255,Math.round(peak*255));
      }
    }
    this.track.peaks = peaks;
  }
  async ready() {
    this.wake = (this.wake || 0) + 1;
    if (this.stretch) { await this.context.resume(); return; }
    if (!this.opening) this.opening = this.openGraph().finally(()=>{this.opening=null;});
    await this.opening;
  }
  async openGraph() {
    const buffer = this.decoded;
    const ctx = this.context = new AudioContext({sampleRate:buffer.sampleRate,latencyHint:'interactive'});
    try {
      await ctx.resume();
      const stretch = await Stretch(ctx);
      this.request.signal.throwIfAborted();
      const channels = Array.from({length:Math.min(2,buffer.numberOfChannels)}, (_, i) => buffer.getChannelData(i).slice());
      await stretch.addBuffers(channels, channels.map(c => c.buffer));
      this.vox = vocalStage(ctx, stretch);
      const gain = this.output = ctx.createGain(); gain.gain.value = 0;
      this.vox.output.connect(gain).connect(ctx.destination);
      await stretch.setUpdateInterval(1/14, () => this.onTick());
      this.request.signal.throwIfAborted();
      this.stretch = stretch;
      this.decoded = null;
    } catch (err) {
      if (ctx.state !== 'closed') await ctx.close();
      throw err;
    }
  }
  startAudition(state,onError) {
    this.stopAudition();
    const drag = this.audition = {state,pos:state.position,ready:false,next:0};
    this.ready().then(()=>{
      if (this.audition !== drag) return;
      drag.ready=true;
      this.auditionAt(drag.pos);
    }).catch(err=>{if(this.audition===drag)onError(err);});
  }
  auditionAt(pos) {
    const drag=this.audition;
    if (!drag) return;
    drag.pos=pos;
    if (!drag.ready || drag.timer) return;
    const delay=drag.next-performance.now();
    if(delay>0) {
      drag.timer=setTimeout(()=>{drag.timer=null;this.auditionAt(drag.pos);},delay);
      return;
    }
    drag.next=performance.now()+42;
    const {state}=drag, now=this.context.currentTime;
    this.vox.amount(state.vox);
    this.stretch.schedule({active:true,input:Math.min(pos,Math.max(0,this.track.duration-.12*state.rate)),
      rate:state.rate,semitones:state.capo+state.fine/100,loopStart:0,loopEnd:0});
    const gain=this.output.gain;
    gain.cancelScheduledValues(now);
    gain.setTargetAtTime(this.volume,now,.004);
    gain.setTargetAtTime(0,now+.13,.006);
    clearTimeout(drag.quiet);
    drag.quiet=setTimeout(()=>{if(this.audition===drag)this.stretch.schedule({active:false});},190);
  }
  stopAudition() {
    const drag=this.audition;
    if (!drag) return;
    clearTimeout(drag.timer); clearTimeout(drag.quiet);
    this.audition=null;
    this.stretch?.schedule({active:false});
    if(this.output) {
      const now=this.context.currentTime;
      this.output.gain.cancelScheduledValues(now);
      this.output.gain.setValueAtTime(0,now);
    }
  }
  apply(state) {
    if (!this.stretch) return;
    this.vox.amount(state.vox);
    this.anchor = this.context.currentTime;
    this.output.gain.cancelScheduledValues(this.anchor);
    this.output.gain.setTargetAtTime(state.playing ? this.volume : 0,this.anchor,.004);
    this.offset = state.position;
    this.rate = state.rate;
    this.stretch.schedule({active:state.playing, input:state.position, rate:state.rate,
      semitones:state.capo + state.fine / 100, loopStart:state.loop ? state.a : 0, loopEnd:state.loop ? state.b : 0});
  }
  position(state) {
    if (!state.playing || this.anchor == null) return state.position;
    let pos = this.offset + (this.context.currentTime - this.anchor) * this.rate;
    if (state.loop && pos >= state.b) pos = state.a + (pos - state.a) % (state.b - state.a);
    return Math.min(this.track.duration, Math.max(0, pos));
  }
  pause() {
    const wake = this.wake;
    Promise.resolve(this.opening).then(()=>{
      if (wake===this.wake && this.context?.state==='running') return this.context.suspend();
    }).catch(()=>{});
  }
  close() {
    this.stopAudition();
    this.request.abort();
    this.decoded = null;
    if (this.context && this.context.state !== 'closed') this.context.close();
  }
}
