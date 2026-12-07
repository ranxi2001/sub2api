// Actual order component, child table/dialog and repository CSS; synthetic API only.
import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { createRequire } from 'node:module'
import { mkdirSync, writeFileSync, rmSync } from 'node:fs'
import { resolve, join } from 'node:path'
import { pathToFileURL } from 'node:url'
const root=resolve('frontend'), output=process.env.EVIDENCE_DIR, req=createRequire(join(root,'package.json'))
const {createServer}=req('vite'), vue=req('@vitejs/plugin-vue').default
const {chromium}=createRequire(join(process.env.PLAYWRIGHT_ROOT,'package.json'))('playwright')
const theme=(await import(pathToFileURL(join(root,'tailwind.config.js')).href)).default
const base=process.env.SOURCE_BASE || '7d6f913be62bd56106ef6f1e4461788de5f7ce8d'
const prefix=`.payment-review-${process.pid}`, files=[]
const create=(name,text)=>{const path=join(root,name);writeFileSync(path,text,{flag:'wx'});files.push(path);return path}
const order={id:42,user_id:41,user_email:'fixture@example.invalid',out_trade_no:'FIXTURE-PAYMENT-0042',status:'FAILED',order_type:'balance',payment_type:'usdc.base',amount:28.88,pay_amount:28.88,currency:'CNY',fee_rate:0,created_at:'2026-12-07T00:00:00Z',expires_at:'2026-12-07T01:00:00Z',paid_at:'2026-12-07T00:05:00Z',failed_at:'2026-12-07T00:05:00Z',failed_reason:'付款已收到；请管理员核对支付记录后批准重试到账',payment_review_required:true}
const manifest={commit:execFileSync('git',['rev-parse','HEAD'],{encoding:'utf8'}).trim(),base,scope:'Actual AdminOrdersView, OrderTable and BaseDialog, real repository CSS; shell and HTTP use fixtures; no production or payment network',images:[],errors:[]}
let browser,server
try{
 mkdirSync(output,{recursive:true})
 create(`src/views/admin/orders/${prefix}-Before.vue`,execFileSync('git',['show',`${base}:frontend/src/views/admin/orders/AdminOrdersView.vue`]))
 const shell=create(`${prefix}-Shell.vue`,'<template><main class="p-8"><slot /></main></template>')
 create(`${prefix}.html`,`<html lang="zh"><meta charset="utf-8"><div id="app"></div><script type="module" src="./${prefix}.js"></script></html>`)
 create(`${prefix}.js`,`import {createApp,h} from 'vue';import {createPinia} from 'pinia';import {createI18n} from 'vue-i18n';import {createRouter,createMemoryHistory} from 'vue-router';import Current from '/src/views/admin/orders/AdminOrdersView.vue';import Before from '/src/views/admin/orders/${prefix}-Before.vue';import zh from '/src/i18n/locales/zh/index.ts';import '/src/style.css';const app=createApp({render:()=>h(new URLSearchParams(location.search).get('mode')==='before'?Before:Current)});app.use(createPinia());app.use(createI18n({legacy:false,locale:'zh-CN',messages:{'zh-CN':zh}}));app.use(createRouter({history:createMemoryHistory(),routes:[{path:'/:pathMatch(.*)*',component:{render:()=>null}}]}));app.mount('#app');`)
 server=await createServer({root,configFile:false,plugins:[vue()],resolve:{alias:[{find:'@/components/layout/AppLayout.vue',replacement:shell},{find:'@',replacement:join(root,'src')}]},css:{postcss:{plugins:[req('tailwindcss')({...theme,content:[join(root,'src/**/*.{vue,ts,js}'),shell]}),req('autoprefixer')()]}},server:{host:'127.0.0.1',port:4197,strictPort:true},cacheDir:join(root,prefix+'-cache')})
 await server.listen();browser=await chromium.launch()
 const page=await browser.newPage({viewport:{width:1440,height:1050}}), retries=[]
 page.on('pageerror',e=>manifest.errors.push(e.message))
 await page.route('**/*',async route=>{
  const u=new URL(route.request().url())
  if(u.origin!=='http://127.0.0.1:4197')return route.abort()
  if(u.pathname.startsWith('/api/')){
   let data={}
   if(u.pathname.endsWith('/orders'))data={items:[order],total:1}
   if(u.pathname.endsWith('/orders/42'))data=order
   if(u.pathname.endsWith('/logs'))data=[]
   if(u.pathname.endsWith('/retry')){retries.push(route.request().postDataJSON());data={}}
   return route.fulfill({json:{code:0,data}})
  }
  return route.continue()
 })
 const url=`http://127.0.0.1:4197/${prefix}.html`
 for(const mode of ['before','after']){
  await page.goto(url+'?mode='+mode,{waitUntil:'networkidle'})
  await page.getByRole('button',{name:'查看',exact:true}).first().click()
  await page.getByRole('dialog').waitFor()
  await page.getByRole('dialog').getByText('FIXTURE-PAYMENT-0042',{exact:true}).waitFor()
  await page.waitForFunction(()=>{const overlay=document.querySelector('[role=dialog]');const panel=overlay?.querySelector('.modal-content');return panel && !overlay.classList.contains('modal-enter-active') && getComputedStyle(overlay).opacity==='1' && getComputedStyle(panel).opacity==='1' && panel.getBoundingClientRect().height>100})
  await page.screenshot({path:join(output,mode+'.png'),animations:'disabled'});manifest.images.push(mode+'.png')
 }
 await page.goto(url+'?mode=after',{waitUntil:'networkidle'})
 page.once('dialog',async dialog=>{assert(dialog.message().includes('付款'));await dialog.dismiss()})
 await page.getByRole('button',{name:'重试',exact:true}).click()
 assert.equal(retries.length,0)
 page.once('dialog',async dialog=>{assert(dialog.message().includes('付款'));await dialog.accept()})
 const sent=page.waitForResponse(response=>response.url().endsWith('/orders/42/retry'))
 await page.getByRole('button',{name:'重试',exact:true}).click();await sent
 assert.deepEqual(retries,[{confirm:true}]);manifest.cancelAndConfirm=true
 assert.deepEqual(manifest.errors,[])
 writeFileSync(join(output,'manifest.json'),JSON.stringify(manifest,null,2)+'\n')
}finally{
 if(browser)await browser.close();if(server)await server.close()
 for(const path of files)rmSync(path,{force:true});rmSync(join(root,prefix+'-cache'),{recursive:true,force:true})
}
