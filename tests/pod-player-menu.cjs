// Run against a fresh cmd/weazlfixture with alice and bob.
const assert = require('node:assert/strict');
const { chromium } = require('playwright');

(async () => {
  const browser = await chromium.launch({ executablePath: '/usr/bin/chromium', headless: true });
  try {
    const page = await browser.newPage({viewport: {width: 1440, height: 940}});
    await page.goto(process.env.TEST_URL || 'http://127.0.0.1:4003');
    async function login(user) {
      await page.locator('#login-form [name=username]').fill(user);
      await page.locator('#login-form [name=password]').fill('test-password');
      await page.locator('#login-form button').click();
      await page.getByRole('button', {name: 'Open Dive', exact: true}).waitFor();
      await page.locator('nav [data-view=we4zlp0d]').click();
      await page.locator('.pod-manage summary').click();
    }
    async function pair(name) {
      await page.getByLabel('Player name').fill(name);
      await page.getByRole('button', {name:'Pair new player'}).click();
      await page.getByRole('heading', {name, exact:true}).waitFor();
      return page.locator('#pod-device').inputValue();
    }
    await login('alice');
    await page.getByRole('heading', {name:'No paired players'}).waitFor();
    assert.equal(await page.locator('#pod-device option').count(), 0);
    const aliceID = await pair('Alice Mini');
    await pair('Alice Car');
    for (const width of [1440, 390]) {
      await page.setViewportSize({width, height:844});
      assert.equal(await page.evaluate(() => {
        const menu = document.querySelector('.pod-players-menu');
        const box = menu.getBoundingClientRect();
        const panel = document.querySelector('.pod-sync-panel').getBoundingClientRect();
        const x = Math.max(box.left, panel.left) + 6;
        const y = Math.max(box.top, panel.top) + 6;
        return box.left >= 0 && box.right <= innerWidth && x < Math.min(box.right, panel.right) &&
          y < Math.min(box.bottom, panel.bottom) && menu.contains(document.elementFromPoint(x, y));
      }), true, 'open menu should receive clicks over Sync activity');
    }
    await page.locator('#pod-device').selectOption(aliceID);
    await page.getByRole('heading', {name:'Alice Mini', exact:true}).waitFor();
    await page.locator('.pod-manage summary').click();
    await page.evaluate(async () => {
      const {flightAPI} = await import('/flight-api.js');
      for (let i=1; i<=50; i++) {
        const name='Album '+String(i).padStart(2,'0');
        await flightAPI('portable/send','POST',{kind:'album',id:String(i),name,tracks:[i+'-0']});
      }
      await (await import('/pod-library.js')).refreshPodLibrary();
    });
    const prev = page.getByRole('button', {name:'Previous album page'});
    const next = page.getByRole('button', {name:'Next album page'});
    await page.getByText('Page 1 of 7').waitFor();
    assert.equal(await prev.isDisabled(), true);
    assert.equal(await page.locator('.pod-warez-list li').count(), 8);
    await next.click();
    await page.getByRole('button', {name:'Drop from sync · Album 09',exact:true}).click();
    await page.getByRole('button', {name:'Undo drop · Album 09',exact:true}).waitFor();
    await prev.click();
    await page.getByText('Page 1 of 7').waitFor();
    await next.click();
    await page.getByRole('button', {name:'Undo drop · Album 09',exact:true}).click();
    await page.getByRole('button', {name:'Drop from sync · Album 09',exact:true}).waitFor();
    for (let n=3;n<=7;n++) {
      await next.click();
      await page.getByText('Page '+n+' of 7').waitFor();
    }
    assert.equal(await next.isDisabled(), true);
    assert.equal(await page.locator('.pod-warez-list li').count(), 2);
    await page.setViewportSize({width:1440,height:940});
    await page.locator('#account').click();
    await page.getByRole('button', {name:'Sign out', exact:true}).click();
    await login('bob');
    await page.getByRole('heading', {name:'No paired players'}).waitFor();
    const bobID = await pair('Bob Mini');
    await page.evaluate(async id => {
      (await import('/flight-api.js')).choosePod(id);
      (await import('/pod-status.js')).startPodStatus();
    }, aliceID);
    await page.waitForFunction(id => document.querySelector('#pod-device')?.value === id, bobID);
    assert.deepEqual(await page.locator('#pod-device option').allTextContents(), ['Bob Mini']);
    assert.equal(await page.locator('.pod-warez-list li').count(), 0);
    const denied = await page.evaluate(async id =>
      (await fetch('/api/v1/portable/status',{headers:{'X-Weazl-Pod':id}})).status, aliceID);
    assert.equal(denied, 404);
    console.log('PASS player menu hit testing, account switch and stale selection, 50 albums and paged Drop/Undo');
  } finally {
    await browser.close();
  }
})().catch(error => { console.error(error); process.exitCode=1; });
