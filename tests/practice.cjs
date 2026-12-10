// Use a running cmd/weazlfixture on localhost. No external media required.
const assert = require('node:assert/strict');
const {chromium} = require(process.env.PLAYWRIGHT_MODULE || 'playwright');

(async () => {
  const url = process.env.TEST_URL || 'http://127.0.0.1:4003';
  assert.equal(new URL(url).hostname, '127.0.0.1');
  const browser = await chromium.launch({executablePath:process.env.BROWSER_BIN || '/usr/bin/chromium',headless:true});
  try {
    const page = await browser.newPage({viewport:{width:1440,height:950}});
    const errors = [], media = [];
    page.on('pageerror', error => errors.push(error.message));
    page.on('response', res => { if (res.url().includes('/api/media/stream?') && res.ok()) media.push(res.url()); });
    const previous = url + '/healthz';
    await page.goto(previous);
    await page.goto(url);
    await page.locator('#login-form [name=username]').fill('alice');
    await page.locator('#login-form [name=password]').fill('test-password');
    await page.locator('#login-form button').click();
    await page.locator('nav [data-view=songs]').click();
    const row = page.locator('.track-row').first(), title = await row.locator('strong').innerText();
    const trigger = row.locator('[data-quick-open]');
    await row.click({button:'right'});
    await page.getByRole('menuitem',{name:'Learn song'}).click();
    const f = page.frameLocator('iframe[title="Learn song"]');
    await f.getByRole('heading',{name:title,exact:true}).waitFor();
    const wave = f.locator('#scope'), zoom = f.locator('#zoom-value');
    await f.getByRole('group',{name:'Waveform zoom'}).getByText('Zoom',{exact:true}).waitFor();
    const box = await wave.boundingBox(), x=box.x+box.width*.6, y=box.y+box.height/2;
    // At full-song zoom the playhead starts clipped against the left edge.
    assert.equal(await zoom.textContent(),'1×');
    await page.mouse.move(box.x+3,y);await page.mouse.down();
    assert.ok(await wave.evaluate(el=>el.classList.contains('scrubbing')));
    await page.mouse.move(x,y,{steps:5});await page.mouse.up();
    assert.equal(await f.locator('#loop').isDisabled(),true);
    assert.notEqual(await f.locator('#elapsed').textContent(),'0:00.0');
    await page.mouse.click(box.x+1,y);await page.keyboard.press('ArrowLeft');
    await page.mouse.move(x,y); await page.mouse.wheel(0,-140);
    await f.locator('#zoom-value').evaluate(el => new Promise(resolve => {
      if(parseFloat(el.value)>1) return resolve(); new MutationObserver((_,o)=>{o.disconnect();resolve();}).observe(el,{childList:true,subtree:true});
    }));
    const wheel = parseFloat(await zoom.textContent()); assert.ok(wheel>1);
    await wave.evaluate(el=>{
      const rect=el.getBoundingClientRect(), x=rect.left+.6*rect.width;
      el.dispatchEvent(new WheelEvent('wheel',{deltaY:-20,ctrlKey:true,clientX:x,cancelable:true}));
    });
    assert.ok(parseFloat(await zoom.textContent())>wheel);
    await wave.evaluate(el=>{
      for (const [name,scale] of [['gesturestart',1],['gesturechange',.5],['gestureend',.5]]) {
        const event=new Event(name,{cancelable:true});Object.assign(event,{scale,clientX:el.getBoundingClientRect().left+50});el.dispatchEvent(event);
      }
    });
    assert.ok(parseFloat(await zoom.textContent())<wheel);
    await page.mouse.wheel(0,1000);await f.getByRole('button',{name:'Zoom in'}).click();
    await wave.focus();await page.keyboard.press('ArrowRight'); assert.equal(await f.locator('#elapsed').textContent(),'0:00.5');
    await page.keyboard.press('ArrowLeft');
    // Scrub farther than a single visible window without leaving this zoom.
    await page.mouse.click(x,y);
    for(let i=0;i<3;i++) await f.locator('#zoom-in').click();
    const scale=await zoom.textContent();
    const position=async()=>{const [m,t]=(await f.locator('#elapsed').textContent()).split(':');return +m*60+Number(t);};
    const start=await position();
    const handle=await f.locator('#cursor').boundingBox();
    await page.mouse.move(handle.x+1,box.y+4);await page.mouse.down();
    await page.mouse.move(box.x+box.width-1,y,{steps:6});await page.waitForTimeout(800);await page.mouse.up();
    assert.ok(await position()>start+1);
    assert.equal(await zoom.textContent(),scale);
    await f.locator('#play').click();await f.getByRole('button',{name:'Pause',exact:true}).waitFor();
    await page.waitForTimeout(350);
    const pinned=await f.locator('#cursor').boundingBox();
    assert.ok(Math.abs(pinned.x-(box.x+box.width/2))<4,'zoomed waveform should follow the playhead');
    await f.locator('#play').click();
    await page.mouse.move(box.x+box.width*.24,y);await page.mouse.down();await page.mouse.move(box.x+box.width*.65,y,{steps:5});await page.mouse.up();
    await f.locator('[data-rate="0.5"]').click();
    await f.locator('#pitch-up').click();await f.locator('#fine').fill('-20');
    await f.locator('#loop').click();
    await f.getByRole('button',{name:'Pause',exact:true}).waitFor({timeout:12000});
    await f.getByRole('button',{name:'Reset fine tune to zero cents'}).click();
    assert.equal(await f.locator('#cents').textContent(),'0 ¢');
    assert.equal(await f.locator('#pitch-value').textContent(),'+1 st');
    assert.equal(await f.locator('#loop').getAttribute('aria-pressed'),'true');
    const first=await f.locator('#elapsed').textContent();
    await page.waitForTimeout(660);assert.notEqual(await f.locator('#elapsed').textContent(),first);
    await f.locator('#vox').fill('65');
    assert.equal(media.length,1,'Waveform and practice share a single library stream');
    await page.goBack();
    assert.equal(new URL(page.url()).pathname,'/', 'Back from a library practice song must stay in WeazlMusic');
    await page.locator('#modal').waitFor({state:'hidden'});
    assert.equal(await row.locator('strong').innerText(),title);
    await page.goForward();
    await f.getByRole('heading',{name:title,exact:true}).waitFor();
    await page.keyboard.press('Escape');await page.locator('#modal').waitFor({state:'hidden'});
    await trigger.click();await page.getByRole('menuitem',{name:'Learn song'}).click();
    await f.getByRole('heading',{name:title,exact:true}).waitFor();
    assert.equal(await f.locator('#pitch-value').textContent(),'+1 st');
    assert.equal(await f.locator('#vox-value').textContent(),'65%');
    await page.setViewportSize({width:390,height:844});
    assert.ok(await f.locator('body').evaluate(el=>el.scrollWidth<=el.ownerDocument.defaultView.innerWidth));
    await f.getByRole('button',{name:'Back to library'}).click();await page.locator('#modal').waitFor({state:'hidden'});
    assert.equal(await row.locator('strong').innerText(),title);
    await page.locator('#practice-open').click();
    await f.locator('#video').fill('https://example.com/watch?v=wrong');
    await f.locator('#video-form button').click();
    await f.getByText('Paste an HTTPS YouTube link that opens one video.').waitFor();
    await f.locator('#search').fill('Radiohead');
    await f.locator('#songs .open').first().click();
    await f.locator('#scope').waitFor();
    await page.goBack();
    await f.locator('#search').waitFor();
    assert.equal(await f.locator('#search').inputValue(),'Radiohead');
    await f.locator('#songs .open').first().waitFor();
    await page.goForward();
    await f.locator('#scope').waitFor();
    await f.getByRole('button',{name:'Change song'}).click();
    assert.equal(await f.locator('#search').inputValue(),'Radiohead');
    await f.getByRole('button',{name:'Back to library'}).click();
    await page.locator('#modal').waitFor({state:'hidden'});
    await page.goBack();
    assert.equal(page.url(),previous,'Closing practice must leave ordinary browser Back intact');
    assert.deepEqual(errors,[]);
    console.log('PASS library menus, authenticated waveform + single stream, wheel and pinch, transport, DSP controls, loop/reset, browser Back/Forward, picker search restoration and mobile layout.');
  } finally {await browser.close();}
})().catch(e=>{console.error(e);process.exitCode=1;});
