// Uses an isolated testnav + web server, never production credentials or content.
const assert=require('node:assert/strict');
const {chromium}=require('playwright');
(async()=>{
 const browser=await chromium.launch({headless:true,executablePath:'/usr/bin/chromium',args:['--no-sandbox']});
 try {
 const page=await browser.newPage({viewport:{width:1440,height:1000}}),errors=[];
 for(const asset of ['render.js','style.css']) await page.route('**/'+asset,route=>route.fulfill({contentType:asset.endsWith('.css')?'text/css':'text/javascript',body:require('node:fs').readFileSync('web/'+asset,'utf8')}));
 await page.route('**/pod-library.js',route=>route.fulfill({contentType:'text/javascript',body:require('node:fs').readFileSync('web/pod-library.js','utf8')}));
 page.on('pageerror',e=>errors.push(e.message));
 await page.goto(process.env.TEST_URL||'http://127.0.0.1:4013');
 if(await page.locator('#login-form').isVisible()) {
 await page.locator('#login-form [name=username]').fill('weazladmin');await page.locator('#login-form [name=password]').fill('admin');await page.locator('#login-form button').click();
 if(await page.locator('#admin-form').count()) { await page.locator('#admin-form [name=navidromeURL]').fill('http://127.0.0.1:4534');await page.locator('#admin-form [name=provider]').selectOption('off');await page.locator('#admin-form button').click(); }
 await page.locator('#account').click();await page.getByRole('button',{name:'Sign out',exact:true}).click();
 await page.locator('#login-form [name=username]').fill('alice');await page.locator('#login-form [name=password]').fill('test-password');await page.locator('#login-form button').click(); }
 await page.getByRole('button',{name:'Open Dive',exact:true}).waitFor();
 const setup=await page.evaluate(async()=>{
  const {flightAPI,choosePod}=await import('/flight-api.js');
  const {data}=await flightAPI('portable/devices','POST',{name:'Test H2'});choosePod(data.device.id);
  await flightAPI('portable/send','POST',{kind:'album',id:'0',name:'Sent album <test>',tracks:['0-0','0-1']});
  await flightAPI('portable/send','POST',{kind:'playlist',id:'p1',name:'Sent mix',tracks:['0-1','0-0','0-1']});
  const other=await flightAPI('portable/devices','POST',{name:'Other player'});
  return {pod:data.device.id,other:other.data.device.id};
 });
 await page.locator('nav [data-view=we4zlp0d]').click();
 await page.locator('#pod-library [data-pod-kind=album]').waitFor();
 assert.equal(await page.locator('#pod-library [data-pod-kind=album]').count(),1);
 assert.equal(await page.locator('#pod-library [data-pod-kind=playlist]').count(),1);
 assert.match(await page.locator('#pod-library').innerText(),/My WAR3Z/);
 assert.match(await page.locator('[data-pod-kind=album]').innerText(),/Sent album <test>/);
 assert.match(await page.locator('[data-pod-kind=playlist]').innerText(),/3 tracks · Queued/);
 await page.locator('.pod-warez img').scrollIntoViewIfNeeded();
 await page.waitForFunction(()=>document.querySelector('.pod-warez img')?.naturalWidth>0);
 assert.equal(await page.locator('.pod-warez .pod-albums .album-card').count(),1);
 assert.equal(await page.evaluate(()=>document.querySelector('#pod-library').previousElementSibling.querySelector('h2').textContent),'New in the Crates');
 await page.screenshot({path:'/tmp/weazlmusic-my-war3z.png',fullPage:true});
 await page.locator('#pod-device').selectOption(setup.other);
 await page.getByText('Send an album to this player to find it here.').waitFor();
 assert.equal(await page.locator('[data-pod-kind=album]').count(),0);
 await page.locator('#pod-device').selectOption(setup.pod);await page.locator('[data-pod-kind=album]').waitFor();
 await page.locator('[data-pod-kind=album]').click();await page.locator('.track-row').first().waitFor();
 await page.locator('nav [data-view=songs]').click();await page.locator('.track-row').first().waitFor();
 await page.locator('nav [data-view=artists]').click();await page.locator('[data-artist]').first().waitFor();
 await page.locator('[data-artist]').first().click();await page.locator('.album-tile').first().waitFor();
 await page.locator('nav [data-view=we4zlp0d]').click();await page.locator('[data-pod-kind=playlist]').waitFor();
 await page.setViewportSize({width:390,height:844});
 await page.screenshot({path:'/tmp/weazlmusic-my-war3z-mobile.png',fullPage:true});
 assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth),false,'mobile overflow');
 assert.deepEqual(errors,[]);
 console.log('PASS real server send/library UI, escaped titles, selected-player isolation, album navigation, Songs and Artists, mobile layout');
 } finally {await browser.close();}
})().catch(e=>{console.error(e);process.exit(1)});
