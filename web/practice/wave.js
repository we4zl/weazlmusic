export const clamp = (n, lo, hi) => Math.max(lo, Math.min(hi, n));
export function time(seconds, precision = 0) {
  const value = Math.max(0, Math.round(seconds * 10**precision) / 10**precision);
  const sec = (value % 60).toFixed(precision).padStart(precision ? precision+3 : 2, '0');
  return Math.floor(value / 60) + ':' + sec;
}
export function readTime(text) {
  const match = /^(?:(\d+):)?(\d+(?:\.\d+)?)$/.exec(text.trim());
  if (!match || (match[1] && +match[2] >= 60)) return NaN;
  return (Number(match[1]) || 0) * 60 + Number(match[2]);
}
export class Waveform {
  constructor({seek, select, changed, beginScrub, previewScrub, endScrub}) {
    this.el = document.querySelector('#scope');
    this.canvas = document.querySelector('#wave');
    this.cursor = document.querySelector('#cursor');
    this.shade = document.querySelector('#shade');
    this.ruler = document.querySelector('#ruler');
    this.seek = seek;
    this.select = select;
    this.changed = changed;
    this.beginScrub = beginScrub;
    this.previewScrub = previewScrub;
    this.endScrub = endScrub;
    new ResizeObserver(() => this.draw()).observe(this.el);
    this.el.addEventListener('wheel', e => {
      if (!this.track || this.drag || !e.deltaY) return;
      e.preventDefault();
      if (this.gesture) return;
      const unit = e.deltaMode === 1 ? 16 : e.deltaMode === 2 ? this.el.clientHeight : 1;
      const amount = clamp(e.deltaY * unit * (e.ctrlKey ? .012 : .004), -1.5, 1.5);
      this.zoomAt(this.zoom * Math.exp(-amount), this.fraction(e.clientX));
    }, {passive:false});
    // Safari trackpads expose magnification through gesture events.
    this.el.addEventListener('gesturestart', e => {
      if (!this.track) return;
      e.preventDefault(); this.gesture = {zoom:this.zoom, fraction:this.fraction(e.clientX)};
    }, {passive:false});
    this.el.addEventListener('gesturechange', e => {
      if (!this.gesture) return;
      e.preventDefault(); this.zoomAt(this.gesture.zoom * e.scale, this.gesture.fraction);
    }, {passive:false});
    this.el.addEventListener('gestureend', e => {
      if (this.gesture) { e.preventDefault(); this.gesture = null; }
    }, {passive:false});
    this.el.onpointerdown = e => this.down(e);
    this.el.onpointermove = e => this.move(e);
    this.el.onpointerup = e => this.up(e);
    this.el.onpointercancel = () => this.cancelDrag();
    this.el.onlostpointercapture = () => this.cancelDrag();
  }
  set(track, state) {
    clearTimeout(this.panTimer);
    this.track = track; this.state = state;
    this.zoom = 1; this.start = 0; this.drag = null; this.gesture = null;
    this.draw();
  }
  get span() { return this.track.duration / this.zoom; }
  fraction(x) {
    const rect = this.el.getBoundingClientRect();
    return Number.isFinite(x) ? clamp((x-rect.left)/rect.width, 0, 1) : .5;
  }
  point(x) { return this.start + this.span * this.fraction(x); }
  zoomAt(level, fraction) {
    const anchor = this.start + this.span * fraction;
    this.zoom = clamp(level, 1, 32);
    this.start = clamp(anchor - fraction * this.span, 0, this.track.duration - this.span);
    this.draw();
  }
  changeZoom(factor) {
    const anchor = this.state.a == null ? this.state.position : (this.state.a + this.state.b) / 2;
    this.zoom = clamp(this.zoom * factor, 1, 32);
    this.start = clamp(anchor - this.span/2, 0, this.track.duration - this.span);
    this.draw();
  }
  down(e) {
    if (e.button !== 0 || !e.isPrimary) return;
    this.el.focus({preventScroll:true});
    this.el.setPointerCapture(e.pointerId);
    const t = this.point(e.clientX), threshold = this.span * 7 / this.el.clientWidth;
    const {a,b} = this.state;
    const handle = a == null ? null : Math.abs(t-a) <= threshold ? 'a' : Math.abs(t-b) <= threshold ? 'b' : null;
    const cursorTime = this.state.position;
    const nearCursor = !this.cursor.hidden && Math.abs(t-cursorTime) <= this.span*12/this.el.clientWidth;
    if (nearCursor && (!handle || e.target === this.cursor || e.clientY < this.el.getBoundingClientRect().top+20)) {
      const resume = this.beginScrub();
      this.drag = {playhead:true, resume, x:e.clientX, origin:this.state.position, pos:this.state.position, start:this.start};
      this.el.classList.add('scrubbing');
    } else {
      this.drag = {x:e.clientX, origin:t, a, b, handle, moved:false};
    }
  }
  scrub(x, pan = false) {
    const d = this.drag;
    if (!d?.playhead) return;
    clearTimeout(this.panTimer);
    d.x = x;
    const box = this.el.getBoundingClientRect();
    const edge = Math.min(42, box.width*.1);
    const left = clamp((box.left+edge-x)/edge,0,2);
    const right = clamp((x-box.right+edge)/edge,0,2);
    const speed = right-left;
    if (pan && speed) {
      this.start = clamp(this.start + speed*this.span*.035,0,this.track.duration-this.span);
      this.draw();
    }
    d.pos = this.point(x);
    this.previewScrub(d.pos);
    this.mark(d.pos,false);
    if ((speed<0 && this.start>0) || (speed>0 && this.start<this.track.duration-this.span)) {
      this.panTimer = setTimeout(() => this.scrub(d.x,true),70);
    }
  }
  finishScrub(cancel) {
    const d = this.drag;
    this.drag = null;
    clearTimeout(this.panTimer);
    this.el.classList.remove('scrubbing');
    if (cancel) { this.start = d.start; this.draw(); }
    this.endScrub(cancel ? d.origin : d.pos,d.resume);
  }
  cancelDrag() {
    if (this.drag?.playhead) { this.finishScrub(true); return; }
    this.drag = null;
    this.region();
    if (this.state) this.changed(this.state.a,this.state.b);
  }
  move(e) {
    if (!this.drag) return;
    if (this.drag.playhead) { this.scrub(e.clientX); return; }
    const d = this.drag, t = this.point(e.clientX);
    if (!d.moved && Math.abs(e.clientX-d.x)<3) return;
    d.moved = true;
    const anchor = d.handle === 'a' ? this.state.b : d.handle === 'b' ? this.state.a : d.origin;
    d.a = Math.min(t, anchor); d.b = Math.max(t, anchor);
    this.region(d.a, d.b);
    this.changed(d.a, d.b);
  }
  up(e) {
    if (!this.drag) return;
    if (this.drag.playhead) { this.scrub(e.clientX); this.finishScrub(false); return; }
    this.move(e);
    const d = this.drag;
    this.drag = null;
    if (d.moved && d.b-d.a >= 0.1) this.select(d.a,d.b);
    else { this.seek(this.point(e.clientX)); this.changed(this.state.a,this.state.b); }
    this.region();
  }
  region(a=this.state?.a,b=this.state?.b) {
    const visible = a != null && b > this.start && a < this.start + this.span;
    this.shade.hidden = !visible;
    if (!visible) return;
    const left = clamp((a-this.start)/this.span,0,1), right = clamp((b-this.start)/this.span,0,1);
    this.shade.style.left = (left*100)+'%';
    this.shade.style.width = ((right-left)*100)+'%';
  }
  mark(pos, following = true) {
    if (!this.track) return;
    if (following && this.zoom > 1 && !this.drag && !this.gesture) {
      const outside = pos < this.start || pos > this.start + this.span;
      if (this.state.playing || outside) {
        const start = clamp(pos - this.span/2, 0, this.track.duration - this.span);
        if (Math.abs(start-this.start) * this.el.clientWidth / this.span >= .5 || outside) {
          this.start = start;
          this.draw();
        }
      }
    }
    const ratio = (pos-this.start)/this.span;
    this.cursor.hidden = ratio < 0 || ratio > 1;
    this.cursor.style.left = 'calc('+clamp(ratio*100,0,100)+'% - 1px)';
  }
  draw() {
    if (!this.track || !this.el.clientWidth) return;
    const w = this.el.clientWidth, h = this.el.clientHeight, dpr = window.devicePixelRatio || 1;
    const c = this.canvas.getContext('2d');
    this.canvas.width = Math.round(w*dpr); this.canvas.height = Math.round(h*dpr);
    c.scale(dpr,dpr);
    const ticks = [0.25,0.5,1,2,5,10,15,30,60,120].find(n => n/this.span*w >= (w<500 ? 56 : 86)) || 120;
    this.ruler.replaceChildren();
    for (let t = Math.ceil(this.start/ticks)*ticks; t <= this.start+this.span+.00001; t += ticks) {
      const x = (t-this.start)/this.span*w;
      c.fillStyle = '#39383e'; c.fillRect(x,0,1,h);
      const label = document.createElement('span');
      label.textContent = time(t, ticks<1 ? 2 : 0);
      label.style.left = clamp(x,17,w-23)+'px';
      this.ruler.append(label);
    }
    c.fillStyle = '#353438'; c.fillRect(0,h/2,w,1);
    const peaks = this.track.peaks, columns = Math.ceil(w/3);
    for (let i=0;i<columns;i++) {
      const lo = Math.floor((this.start+i*this.span/columns)/this.track.duration*peaks.length);
      const hi = Math.min(peaks.length, Math.max(lo+1,Math.floor((this.start+(i+1)*this.span/columns)/this.track.duration*peaks.length)));
      let total = 0;
      for (let j=lo;j<hi;j++) total += peaks[j]*peaks[j];
      const amplitude = Math.sqrt(total/Math.max(1,hi-lo))/255;
      const size = Math.max(1,amplitude*h*.82);
      c.fillStyle = '#a99bc3'; c.fillRect(i*3,(h-size)/2,2,size);
    }
    this.region();
    this.mark(this.state.position,false);
    document.querySelector('#zoom-value').value = Number(this.zoom.toFixed(2))+'×';
    document.querySelector('#zoom-out').disabled = this.zoom===1;
    document.querySelector('#zoom-in').disabled = this.zoom===32;
  }
}
