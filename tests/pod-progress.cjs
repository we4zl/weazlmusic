// Run against a local fixture. Replay the report ordering observed on the Linux Mini.
const {strict: assert} = require('node:assert');
const {chromium} = require('playwright');

(async () => {
  const browser = await chromium.launch({headless:true, executablePath:'/usr/bin/chromium'});
  try {
    const page = await browser.newPage();
    await page.goto(process.env.TEST_URL || 'http://127.0.0.1:4003');
    await page.locator('#login-form [name=username]').fill('alice');
    await page.locator('#login-form [name=password]').fill('test-password');
    await page.locator('#login-form button').click();
    await page.locator('nav [data-view=we4zlp0d]').click();
    const old = new Date(Date.now()-12*3600000).toISOString();
    const now = new Date().toISOString();
    const run = '0082c531-dda2-4842-943e-0280a6a20afe';
    const status = {paired:true, devices:[], pendingChanges:3, writerGeneration:1,
      sync:{state:'ready',stage:'ready',stageDone:1,stageTotal:1,done:80,total:80,observedAt:old},
      music:{latest:{run, phase:'shelves',done:175,total:435,overallDone:215,overallTotal:476,observedAt:now}},
      dock:{phase:'ready',observedAt:old}};
    await page.route('**/api/v1/portable/status', route => route.fulfill({json:{data:status}}));
    const refresh = () => page.evaluate(async () => (await import('/pod-status.js')).startPodStatus());
    const label = page.locator('#pod-dock');
    const meters = page.locator('#pod-progress progress');
    for (const width of [1440,390]) {
      await page.setViewportSize({width,height:844});
      await refresh();
      await page.waitForFunction(() => document.querySelector('#pod-dock').textContent === 'Syncing');
      assert.equal(await meters.nth(0).getAttribute('value'),'40');
      assert.equal(await meters.nth(1).getAttribute('value'),'45');
      assert.match(await page.locator('#pod-progress').textContent(),/Syncing My WAR3Z/);
    }
    const albums = ['delivered','syncing','queued'].map((status,i)=>({
      id:'album-'+i, kind:'album', name:['Finished','In progress','Waiting'][i], tracks:['a','b'], status, completed:i===1?1:0
    }));
    await page.route('**/api/v1/portable/library', r=>r.fulfill({json:{data:{albums,tracks:[],playlists:[]}}}));
    for (const width of [1440,390]) {
      await page.setViewportSize({width,height:844});
      await page.evaluate(async ()=>(await import('/pod-library.js')).refreshPodLibrary());
      const list=page.locator('#pod-library');
      assert.equal(await list.locator('.is-delivered').innerText(),'Delivered');
      assert.match(await list.locator('.is-syncing').innerText(),/Syncing · 50%/);
      assert.equal(await list.getByRole('progressbar', {name:'Sync progress for In progress'}).getAttribute('value'),'50');
      assert.equal(await list.locator('.is-queued').innerText(),'Queued');
      assert.ok(await list.evaluate(el=>el.scrollWidth<=el.clientWidth+1));
    }
    albums[1].status='publishing'; albums[1].completed=2;
    await page.evaluate(async ()=>(await import('/pod-library.js')).refreshPodLibrary());
    assert.match(await page.locator('#pod-library .is-publishing').innerText(),/Publishing · 99%/);
    status.music.latest = {...status.music.latest, phase:'failed', lastStage:'shelves', message:'Card is read-only'};
    await refresh();
    await page.waitForFunction(() => document.querySelector('#pod-dock').textContent.includes('read-only'));
    assert.equal(await meters.nth(0).getAttribute('value'),'40');
    assert.equal(await meters.nth(1).getAttribute('value'),'45');
    status.sync.observedAt = new Date(Date.now()+1000).toISOString();
    status.music.latest = {phase:'ready', observedAt:now};
    await refresh();
    await page.waitForFunction(() => document.querySelector('#pod-dock').textContent === 'Music queued');
    assert.equal(await label.textContent(),'Music queued');
    console.log('PASS stale completion, stage and overall, My WAR3Z, failure freeze and pending sends at desktop/mobile.');
  } finally { await browser.close(); }
})().catch(error=>{ console.error(error);process.exitCode=1; });
