// Run against cmd/weazlfixture with a fresh DATA_DIR.
const assert = require('node:assert/strict');
const {chromium} = require(process.env.PLAYWRIGHT_MODULE || 'playwright');
const base = process.env.TEST_URL || 'http://127.0.0.1:4003';

(async () => {
  assert.equal(new URL(base).hostname, '127.0.0.1');
  const browser = await chromium.launch({headless:true, executablePath:process.env.BROWSER_BIN || '/usr/bin/chromium'});
  try {
    const page = await browser.newPage({viewport:{width:1440, height:900}});
    const errors = [];
    page.on('pageerror', error => errors.push(error.message));
    await page.goto(base);
    await page.locator('#login-form [name=username]').fill('alice');
    await page.locator('#login-form [name=password]').fill('test-password');
    await page.locator('#login-form button').click();
    for (const view of ['home', 'we4zlp0d']) {
      await page.locator('nav [data-view="' + view + '"]').click();
      const needle = page.getByRole('button', {name:'Drop the Needle', exact:true});
      await needle.waitFor();
      assert.equal(await needle.getAttribute('aria-describedby'), 'needle-hint');
      assert.equal(await page.locator('#needle-hint').innerText(), 'Random mix');
      const [mix] = await Promise.all([
        page.waitForResponse(res => res.url().includes('/library/getRandomSongs?') && res.ok()),
        needle.click(),
      ]);
      const tracks = (await mix.json()).randomSongs.song;
      await page.waitForFunction(async id => (await import('/state.js')).state.current?.id === id, String(tracks[0].id));
    }

    await page.locator('nav [data-view="radio"]').click();
    const first = page.locator('.station').filter({has:page.getByRole('heading', {name:'Fixture station 1',exact:true})});
    const second = page.locator('.station').filter({has:page.getByRole('heading', {name:'Fixture station 2',exact:true})});
    const allLit = page.locator('.station-on-air:visible');
    await first.waitFor();
    assert.equal(await allLit.count(), 0);
    const stream = '**/api/radio/stream?**';
    let release;
    const pending = new Promise(resolve => { release = resolve; });
    await page.route(stream, async route => { await pending; await route.continue(); }, {times:1});
    await first.getByRole('button', {name:'Tune in'}).click();
    await page.waitForFunction(() => document.querySelector('#now-title')?.textContent === 'Fixture station 1');
    assert.equal(await allLit.count(), 0, 'The request is still waiting for audio');
    release();
    await first.getByText('ON AIR').waitFor();
    assert.equal(await allLit.count(), 1);
    await page.waitForFunction(async () => (await import('/player.js')).audio.currentTime > 0.1);
    await page.waitForFunction(() => document.querySelector('#now-title')?.textContent.includes('Station 1 cue'));
    assert.ok(!(await first.innerText()).includes('cue'), 'Stream metadata belongs in the player');

    await page.locator('#stop').click();
    await first.getByText('ON AIR').waitFor({state:'hidden'});
    await first.getByRole('button', {name:'Tune in'}).click();
    await first.getByText('ON AIR').waitFor();
    await second.getByRole('button', {name:'Tune in'}).click();
    await second.getByText('ON AIR').waitFor();
    assert.equal(await allLit.count(), 1);
    assert.equal(await first.getByText('ON AIR').isVisible(), false);

    await page.locator('nav [data-view="home"]').click();
    await page.locator('nav [data-view="radio"]').click();
    await second.getByText('ON AIR').waitFor();
    await page.setViewportSize({width:390, height:844});
    const badge = second.getByText('ON AIR');
    assert.ok(await badge.evaluate(el => {
      const rect = el.getBoundingClientRect();
      return rect.right <= el.closest('.station').getBoundingClientRect().right && rect.right <= innerWidth;
    }));

    await page.route(stream, route => route.fulfill({status:503}), {times:1});
    const failed = page.waitForResponse(res => res.url().includes('/api/radio/stream?') && res.status() === 503);
    await first.getByRole('button', {name:'Tune in'}).click();
    await failed;
    await second.getByText('ON AIR').waitFor({state:'hidden'});
    assert.equal(await allLit.count(), 0);
    assert.deepEqual(errors, []);
    console.log('PASS Home and Pod random mix, live decoding and metadata, ON AIR on start/switch/stop/error and after navigation.');
  } finally { await browser.close(); }
})().catch(error => { console.error(error); process.exitCode = 1; });
