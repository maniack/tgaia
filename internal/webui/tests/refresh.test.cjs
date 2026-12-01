const {test}=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs');
const vm=require('node:vm');
const source=fs.readFileSync(require('node:path').join(__dirname,'../assets/app.js'),'utf8');
function section(start,end){return source.slice(source.indexOf(start),source.indexOf(end,source.indexOf(start)))}
function readingFixture(){
 const body={},window={innerHeight:500,scrollY:200,scrollX:0,scrollTo(p){this.scrollY=p.top}};
 const target={parentElement:body,children:[],scrollHeight:100,clientHeight:100};
 const row=(key,top)=>({dataset:{uiKey:key},getBoundingClientRect:()=>({top,bottom:top+100})});
 const context=vm.createContext({document:{body},window,getComputedStyle:()=>({overflowY:'auto'}),restoreScroll:(el,top)=>el.scrollTop=top});
 vm.runInContext(section('function captureReadingPosition','function setText'),context);
 return{context,target,row,window};
}
test('new content above the visible row keeps that row at its reading offset',()=>{
 const {context,target,row,window}=readingFixture();target.children=[row('a',-70),row('b',30)];
 const position=context.captureReadingPosition(target);
 target.children=[row('new',-100),row('a',30),row('b',130)];context.restoreReadingPosition(position);
 assert.equal(window.scrollY,300);
});
test('removed anchor falls back to another visible row',()=>{
 const {context,target,row,window}=readingFixture();target.children=[row('a',-70),row('b',30)];
 const position=context.captureReadingPosition(target);target.children=[row('b',-70)];context.restoreReadingPosition(position);
 assert.equal(window.scrollY,100);
});
test('off-screen list updates do not move the document',()=>{
 const {context,target,row,window}=readingFixture();target.children=[row('a',700)];
 const position=context.captureReadingPosition(target);target.children=[row('a',900)];context.restoreReadingPosition(position);
 assert.equal(window.scrollY,200);
});
test('unchanged file content retains its existing text nodes and selection',()=>{
 const context=vm.createContext({});vm.runInContext(section('function setText','\n\n'),context);
 let writes=0,text='selected content';const node={get textContent(){return text},set textContent(v){writes++;text=v}};
 context.setText(node,'selected content');assert.equal(writes,0);
 context.setText(node,'updated');assert.equal(writes,1);
});
test('older list response cannot overwrite a newer page',async()=>{
 const requests=[];const context=vm.createContext({URLSearchParams,appendListFilters(){},$:()=>({value:''}),snapshot:{data:{}},api:()=>new Promise(resolve=>requests.push(resolve))});
 vm.runInContext(section('const listPages={};','function pager('),context);
 const first=context.fetchList('jobs');const newer=context.fetchList('jobs');
 requests[1]({items:[{id:2}],next_cursor:'new'});await newer;
 requests[0]({items:[{id:1}],next_cursor:'old'});await first;
 assert.equal(context.snapshot.data.jobs[0].id,2);
});
test('scrolling during a slow refresh is not rolled back when it completes',async()=>{
 let finish;const window={scrollY:40};const elements=new Map();
 const context=vm.createContext({window,activeTabName:'tasks',snapshot:{data:{}},csrf:'',selected:null,
  api:()=>new Promise(resolve=>finish=resolve),fetchList:async()=>{},renderMode(){},renderPaged(){},
  $:id=>{if(!elements.has(id))elements.set(id,{});return elements.get(id)},Date});
 vm.runInContext(section('let refreshPromise=null;','async function refreshVisible'),context);
 const pending=context.refresh();window.scrollY=650;finish({group:'test',data:{}});await pending;
 assert.equal(window.scrollY,650);
});
test('a refresh finishing after route navigation does not render the old route',async()=>{
 let finish,renders=0;const context=vm.createContext({activeTabName:'tasks',snapshot:{data:{}},csrf:'',selected:null,
  api:()=>new Promise(resolve=>finish=resolve),fetchList:async()=>{},renderMode(){},renderPaged(){renders++},$:()=>({}),Date});
 vm.runInContext(section('let refreshPromise=null;','async function refreshVisible'),context);
 const pending=context.refresh();context.activeTabName='files';finish({group:'test',data:{}});await pending;
 assert.equal(renders,0);
});
