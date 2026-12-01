'use strict';
const $=id=>document.getElementById(id);let snapshot,csrf='',selected=null,knowledgeVersion=0,knowledgeInitial='',botPromptInitial='',chatBehaviorVersion=0;const roleDrafts=new Map();
function element(tag,text,cls){const e=document.createElement(tag);if(text!==undefined)e.textContent=text;if(cls)e.className=cls;return e}
function icon(name,cls='icon'){const svg=document.createElementNS('http://www.w3.org/2000/svg','svg');svg.setAttribute('class',cls);const use=document.createElementNS('http://www.w3.org/2000/svg','use');use.setAttribute('href','#i-'+name);svg.append(use);return svg}
let noticeTimer;
function notice(text,error=false){const n=$('notice');clearTimeout(noticeTimer);n.textContent=text;n.className=(error?'error ':'')+'show';noticeTimer=setTimeout(()=>{n.className=error?'error':''},error?9000:4000)}
class RequestError extends Error{constructor(message,options={}){super(message);this.name='RequestError';Object.assign(this,options)}}
function safeServerMessage(value){const text=String(value||'').trim().replace(/\s+/g,' ');if(!text||text.length>500||/<[a-z][\s\S]*>/i.test(text))return'';return text}
function describeError(error){
 const e=error instanceof Error?error:Error(String(error||'Unknown error')),status=e.status||0,detail=safeServerMessage(e.serverMessage||e.message),reference=e.requestID?`Request ${e.requestID}`:'',mutation=e.method&&e.method!=='GET';
 if(e.kind==='offline'||(!navigator.onLine&&e.kind==='network'))return{title:'You are offline',message:'Changes cannot be loaded or saved until the connection returns.',action:'Retry',persistent:true,reference};
 if(e.kind==='timeout')return{title:'Request timed out',message:'The server did not respond in time. The operation may still have completed; refresh before repeating a change.',action:'Check again',persistent:true,reference};
 if(e.kind==='network')return{title:'Cannot reach the application',message:mutation?'The change could not be confirmed. Check the latest state before repeating it.':'Check the connection and try again. Existing content remains on screen.',action:mutation?'Check status':'Retry',persistent:true,reference};
 if(status===401)return{title:'Session expired',message:'Sign in again to continue.',action:'Sign in',persistent:true,reference};
 if(status===403&&/csrf/i.test(detail))return{title:'Session needs refreshing',message:'Reload the page before making more changes.',action:'Reload',persistent:true,reference};
 if(status===403)return{title:'Action not allowed',message:detail||'Your account does not have permission for this action.',action:'Dismiss',persistent:false,reference};
 if(status===404)return{title:'Item no longer available',message:detail||'It may have been removed or changed. Refresh the current screen.',action:'Refresh',persistent:false,reference};
 if(status===409)return{title:'Data changed elsewhere',message:detail||'Refresh the latest version before trying the change again.',action:'Refresh',persistent:false,reference};
 if(status===413)return{title:'Request is too large',message:'Reduce the text or attachment size and try again.',action:'Dismiss',persistent:false,reference};
 if(status===429)return{title:'Too many requests',message:'The limit was reached. Wait briefly before trying again.',action:'Retry later',persistent:false,reference};
 if(status>=400&&status<500)return{title:'Check the entered data',message:detail||'The request was rejected. Review the values and try again.',action:'Dismiss',persistent:false,reference};
 if(status>=500)return{title:'Service temporarily unavailable',message:mutation?'The change could not be confirmed. Check the latest state before repeating it.':'The application could not complete the request. Existing content remains available; retry when the service recovers.',action:mutation?'Check status':'Retry',persistent:true,reference};
 if(e.kind==='response')return{title:'Unexpected server response',message:'The application received data it could not read. Refresh and try again.',action:'Refresh',persistent:true,reference};
 return{title:'Something went wrong',message:'The interface could not complete this action. Refresh if the problem continues.',action:'Retry',persistent:true,reference};
}
async function api(path,method='GET',body){
 const controller=new AbortController(),timer=setTimeout(()=>controller.abort(),30000);let response;
 try{response=await fetch(path,{method,headers:{'Content-Type':'application/json','X-CSRF-Token':csrf},body:body===undefined?undefined:JSON.stringify(body),signal:controller.signal})}catch(error){clearTimeout(timer);if(error?.name==='AbortError')throw new RequestError('Request timed out',{kind:'timeout',path,method});throw new RequestError('Network request failed',{kind:navigator.onLine?'network':'offline',path,method})}clearTimeout(timer);
 const raw=await response.text(),requestID=response.headers.get('X-Request-ID')||'';if(response.status===401){location.href='/login';throw new RequestError('Sign in required',{status:401,requestID,path,method})}if(!response.ok)throw new RequestError(safeServerMessage(raw)||`Request failed (${response.status})`,{status:response.status,serverMessage:raw,requestID,path,method,retryAfter:response.headers.get('Retry-After')||''});if(!raw)return null;try{return JSON.parse(raw)}catch{throw new RequestError('Invalid JSON response',{kind:'response',status:response.status,requestID,path,method})}
}
const issues=new Map();let visibleIssue=null;
function renderIssue(){const box=$('system-alert');if(!issues.size){visibleIssue=null;box.hidden=true;return}visibleIssue=Array.from(issues.values()).at(-1);const d=visibleIssue.description;$('system-alert-title').textContent=d.title;$('system-alert-message').textContent=d.message;const ref=$('system-alert-reference');ref.textContent=d.reference||'';ref.hidden=!d.reference;const action=$('system-alert-action');action.textContent=d.action||'Retry';action.hidden=!visibleIssue.retry;box.hidden=false}
function reportIssue(source,error,retry){const description=describeError(error);issues.delete(source);issues.set(source,{source,error,description,retry});renderIssue();return description}
function clearIssue(source){issues.delete(source);renderIssue()}
async function background(source,fn){try{await fn();clearIssue(source)}catch(error){reportIssue(source,error,()=>background(source,fn))}}
function busyControl(event){return event?.submitter||(event?.currentTarget instanceof HTMLButtonElement?event.currentTarget:null)}
function act(fn){return async event=>{if(event)event.preventDefault();const control=busyControl(event),wasDisabled=control?.disabled||false;if(control){control.disabled=true;control.setAttribute('aria-busy','true')}try{await fn(event);clearIssue('action')}catch(error){const description=describeError(error);if(description.persistent)reportIssue('action',error,async()=>{await refreshVisible();clearIssue('action')});notice(`${description.title}. ${description.message}`,true)}finally{if(control?.isConnected){control.disabled=wasDisabled;control.removeAttribute('aria-busy')}}}}
$('system-alert-action').onclick=act(async()=>{if(visibleIssue?.description.action==='Sign in'){location.href='/login';return}if(visibleIssue?.description.action==='Reload'){location.reload();return}await visibleIssue?.retry?.()});
$('system-alert-dismiss').onclick=()=>{if(visibleIssue)clearIssue(visibleIssue.source)};
function button(text,fn,cls='quiet'){const b=element('button',text,cls);b.type='button';b.onclick=act(fn);return b}
function badge(text,warning=false,cls=''){return element('span',text,'tag'+(warning?' warning':'')+(cls?' '+cls:''))}
function cell(row,content){const td=element('td');if(content instanceof Node)td.append(content);else td.textContent=content;row.append(td);return td}
function empty(target,text,cols){target.replaceChildren();if(cols){const row=element('tr'),td=element('td',text,'empty');td.colSpan=cols;row.append(td);target.append(row)}else target.append(element('p',text,'empty'))}
function keyed(node,key,value){node.dataset.uiKey=key;node.dataset.uiSignature=JSON.stringify(value);return node}
function reconcile(target,nodes,emptyText='',cols=0){
 const reading=captureReadingPosition(target);
 const current=new Map(Array.from(target.children).filter(node=>node.dataset.uiKey).map(node=>[node.dataset.uiKey,node]));
 if(!nodes.length){if(target.dataset.emptyText!==emptyText||target.children.length!==1){empty(target,emptyText,cols);target.dataset.emptyText=emptyText}return}
 delete target.dataset.emptyText;let cursor=target.firstElementChild;
 for(const candidate of nodes){const old=current.get(candidate.dataset.uiKey);const node=old&&old.dataset.uiSignature===candidate.dataset.uiSignature?old:candidate;current.delete(candidate.dataset.uiKey);if(node!==cursor)target.insertBefore(node,cursor);if(old&&node!==old){const open=Array.from(old.querySelectorAll('details')).map(d=>d.open);Array.from(node.querySelectorAll('details')).forEach((d,i)=>{if(open[i])d.open=true});old.remove();}cursor=node.nextElementSibling}
 for(const node of current.values())node.remove();
 for(const node of Array.from(target.children))if(!node.dataset.uiKey)node.remove();
 restoreReadingPosition(reading);
}
function syncOptions(target,items,preferred){
 const before=target.value,signature=JSON.stringify(items);if(target.dataset.optionsSignature!==signature){const options=items.map(([value,label])=>{const option=element('option',label);option.value=value;return option});target.replaceChildren(...options);target.dataset.optionsSignature=signature}
 const value=items.some(([candidate])=>String(candidate)===String(before))?before:preferred;if(items.some(([candidate])=>String(candidate)===String(value)))target.value=value;
}
function compactText(value,limit=280){const text=String(value||'');if(text.length<=limit)return element('div',text,'message-preview');const wrap=element('div',undefined,'long-copy'),preview=element('div',text.slice(0,limit).trimEnd()+'…','message-preview'),details=element('details',undefined,'technical');details.append(element('summary','Show full message'),element('p',text));wrap.append(preview,details);return wrap}
function select(options,value){const wrap=element('span',undefined,'select'),s=element('select');for(const [v,label] of options){const o=element('option',label);o.value=v;s.append(o)}if(value!==undefined)s.value=value;wrap.append(s);return {wrap,select:s}}
const fmtTime=v=>new Date(v).toLocaleString(undefined,{dateStyle:'medium',timeStyle:'short'});
const humanInterval=ms=>{const minutes=ms/60000;if(!minutes)return'Once';if(minutes===1440)return'Every day';if(minutes===10080)return'Every week';if(minutes%1440===0)return`Every ${minutes/1440} days`;if(minutes%60===0)return`Every ${minutes/60} hours`;return`Every ${minutes} minutes`};
const prettyJSON=value=>{try{return JSON.stringify(typeof value==='string'?JSON.parse(value):value,null,2)}catch{return String(value||'—')}};
function detailBlock(summary,value){const d=element('details',undefined,'technical');d.append(element('summary',summary),element('pre',prettyJSON(value)));return d}
function actionMenu(label,items){const d=element('details',undefined,'action-menu');const s=element('summary',label||'More');s.setAttribute('aria-label',label||'More actions');d.append(s);const menu=element('div',undefined,'action-menu-popover');for(const item of items){const b=button(item.label,async()=>{d.open=false;await item.action()},item.danger?'danger':'plain');menu.append(b)}d.append(menu);return d}
const scopeKey=s=>`${s.agent_id}/${s.bot_id}/${s.chat_id}/${s.thread_id||0}`;
const chatBehaviorKey=s=>`${s.agent_id}/${s.bot_id}/${s.chat_id}`;
const params=s=>new URLSearchParams({agent_id:s.agent_id,bot_id:s.bot_id,chat_id:s.chat_id||0,thread_id:s.thread_id||0});

// Sheets (native <dialog>) and alerts replace inline forms and window.confirm/prompt.
function sheet(id,open){const d=$(id);if(open){if(!d.open)d.showModal()}else if(d.open)d.close()}
document.querySelectorAll('[data-close]').forEach(b=>b.onclick=()=>sheet(b.dataset.close,false));
function ask({title,message,ok='OK',destructive=false,input=null}){return new Promise(resolve=>{const d=$('alert');$('alert-title').textContent=title;$('alert-message').textContent=message||'';$('alert-message').hidden=!message;const field=$('alert-input');field.hidden=input===null;field.value=input||'';const okBtn=$('alert-ok');okBtn.textContent=ok;okBtn.className=destructive?'destructive-text':'';const done=v=>{d.removeEventListener('close',onClose);d.close();resolve(v)};const onClose=()=>{d.removeEventListener('close',onClose);resolve(null)};okBtn.onclick=()=>done(input===null?true:field.value);$('alert-cancel').onclick=()=>done(null);d.addEventListener('close',onClose);d.showModal();(input===null?(destructive?$('alert-cancel'):okBtn):field).focus()})}
const confirmAsync=(title,message,ok='Delete')=>ask({title,message,ok,destructive:true});


function restoreScroll(element,top){const behavior=element.style.scrollBehavior;element.style.scrollBehavior='auto';element.scrollTop=top;element.style.scrollBehavior=behavior}
// Read position is sampled immediately before a synchronous DOM commit, never
// before a network request. Keep a visible row at the same viewport offset.
function captureReadingPosition(target){
 let container=target;
 while(container&&container!==document.body){if(container.scrollHeight>container.clientHeight&&/auto|scroll/.test(getComputedStyle(container).overflowY))break;container=container.parentElement}
 const scroller=container&&container!==document.body?container:null;
 const top=scroller?scroller.getBoundingClientRect().top:0,bottom=scroller?scroller.getBoundingClientRect().bottom:window.innerHeight;
 const anchors=Array.from(target.children).filter(node=>node.dataset.uiKey).map(node=>({key:node.dataset.uiKey,top:node.getBoundingClientRect().top,bottom:node.getBoundingClientRect().bottom})).filter(row=>row.bottom>top&&row.top<bottom);
 return{target,scroller,anchors};
}
function restoreReadingPosition(state){
 if(!state.anchors.length)return;
 const nodes=new Map(Array.from(state.target.children).map(node=>[node.dataset.uiKey,node]));
 const anchor=state.anchors.find(item=>nodes.has(item.key));if(!anchor)return;
 const delta=nodes.get(anchor.key).getBoundingClientRect().top-anchor.top;
 if(!delta)return;
 if(state.scroller)restoreScroll(state.scroller,state.scroller.scrollTop+delta);
 else window.scrollTo({left:window.scrollX,top:window.scrollY+delta,behavior:'instant'});
}
function setText(target,value){const text=String(value??'');if(target.textContent!==text)target.textContent=text}


// Each route has one owning workspace. Legacy hashes remain valid deep links.
const workspaces = {
 status: {title: 'Overview', tabs: []},
 conversations: {title: 'Conversations', tabs: [['conversations', 'Messages'], ['chat-settings', 'Reply rules']]},
 tasks: {title: 'Scheduled tasks', tabs: []},
 instructions: {title: 'Agent context', tabs: [['instructions', 'Instructions'], ['behaviour', 'Corrections'], ['knowledge', 'Conversation memory'], ['profiles', 'People'], ['shared', 'Shared knowledge'], ['bot-profiles', 'Bot identity']]},
 mcp: {title: 'Tools & files', tabs: [['mcp', 'Integrations'], ['skills', 'Skills'], ['files', 'Virtual files'], ['tool-limits', 'Tool limits']]},
 settings: {title: 'System', tabs: [['settings', 'Runtime'], ['people', 'Users & access'], ['capabilities', 'Components'], ['jobs', 'Jobs'], ['outgoing', 'Deliveries'], ['outcomes', 'Tool calls'], ['audit', 'Audit log']]},
};
const descriptions = {
 status: 'Activity and issues that need your attention.',
 conversations: 'Messages and delivery state for each conversation.',
 'chat-settings': 'When and how the bot replies in a selected conversation.',
 tasks: 'Scheduled prompts, timing and ownership.',
 instructions: 'The instructions used by each bot for its next job.',
 behaviour: 'Review learned corrections and manage active rules.',
 knowledge: 'Long-term memory and facts from a selected conversation.',
 profiles: 'Facts and preferences remembered about people. Permissions are managed in System → Users & access.',
 shared: 'Reference knowledge shared by every bot of the selected agent.',
 'bot-profiles': 'Bot identity and avatar descriptions included in its context.',
 people: 'Roles and blocks apply across every bot and chat of the agent.',
 mcp: 'External connections and the tools each bot may use.',
 skills: 'Reusable programs written by the agent.',
 files: 'Files stored in an isolated conversation context.',
 'tool-limits': 'Limits on tool use for a selected bot.',
 settings: 'Infrastructure settings and their effective values.',
 capabilities: 'Configured components and runtime conditions.',
 jobs: 'Queue jobs, attempts and payload details.',
 outgoing: 'Message delivery and retired queue jobs.',
 outcomes: 'Tool calls and their confirmed or uncertain results.',
 audit: 'Administrative changes and rejected attempts.',
};
const navGroup = name => Object.keys(workspaces).find(key => key === name || workspaces[key].tabs.some(([route]) => route === name));
const titles = Object.fromEntries(Object.entries(descriptions).map(([route, description]) => [route, [workspaces[navGroup(route)].title, description]]));
let activeTabName = '';
function savedTab() {
 const hash = location.hash.slice(1);
 if (titles[hash]) return hash;
 try { const saved = localStorage.getItem('active-tab'); if (titles[saved]) return saved; } catch {}
 return 'status';
}
function renderSectionNav(name) {
 const group = navGroup(name), nav = $('section-nav'), tabs = workspaces[group].tabs;
 nav.hidden = !tabs.length;
 nav.classList.toggle('many-sections', tabs.length > 3);
 $('section-picker-control').hidden = tabs.length <= 3;
 $('section-picker').setAttribute('aria-label', workspaces[group].title + ' section');
 syncOptions($('section-picker'), tabs, name);
 $('section-picker').value = name;
 nav.setAttribute('aria-label', workspaces[group].title);
 const nodes = tabs.map(([route, label]) => {
  const b = button(label, () => tab(route));
  b.classList.toggle('selected', route === name);
  b.setAttribute('aria-current', route === name ? 'page' : 'false');
  if (route === 'behaviour') { const count = element('span', '', 'nav-badge'); count.id = 'behaviour-badge'; count.hidden = true; b.append(count); }
  return b;
 });
 nav.replaceChildren(...nodes);
}
$('skip-content').onclick = () => $('heading').focus();
$('jobs-clear').onclick = act(async()=>{ $('jobs-kind').value=''; $('jobs-status').value=''; await changeJobFilters(); });
$('behaviour-clear').onclick = () => { $('behaviour-chat-filter').value = ''; $('behaviour-status-filter').value = ''; $('behaviour-search').value = ''; renderBehaviour(); };
$('section-picker').onchange = () => tab($('section-picker').value);
function workspaceRoute(group) {
 try { const route = localStorage.getItem('workspace-route/' + group); if (titles[route] && navGroup(route) === group) return route; } catch {}
 return group;
}
function tab(name) {
 if (!titles[name]) name = 'status';
 const previous = activeTabName;
 activeTabName = name;
 try { localStorage.setItem('active-tab', name); localStorage.setItem('workspace-route/' + navGroup(name), name); } catch {}
 const group = navGroup(name);
 document.body.classList.toggle('chat-open', name === 'conversations' && !!selected);
 document.querySelectorAll('.view').forEach(e => e.hidden = e.id !== name);
 document.querySelectorAll('[data-tab]').forEach(e => {
  const active = e.dataset.tab === group;
  e.classList.toggle('selected', active);
  e.setAttribute('aria-current', active ? 'page' : 'false');
 });
 $('more-nav').classList.toggle('selected', ['mcp', 'settings'].includes(group));
 syncWorkspaceContext(name);
 renderSectionNav(name);
 [$('heading').textContent, $('subtitle').textContent] = titles[name];
 document.title = `${titles[name][0]} · tgaia`;
 if (location.hash !== '#' + name) {
  if (previous) history.pushState(null, '', '#' + name);
  else history.replaceState(null, '', '#' + name);
 }
 window.scrollTo({top: 0});
 if (previous && previous !== name && document.activeElement?.id !== 'section-picker') $('heading').focus({preventScroll: true});
 if (name === 'mcp') act(loadMCP)();
 if (name === 'settings') act(loadSettings)();
 if (name === 'instructions') act(loadBotPrompt)();
 if (name === 'tool-limits') act(loadBotLimits)();
 if (name === 'chat-settings') {
  if (selected) $('chat-behavior-scope').value = chatBehaviorKey(selected);
  act(loadChatBehavior)();
 }
 if (name === 'knowledge') act(loadMemory)();
 if (name === 'shared') act(loadKnowledge)();
 if (name === 'skills') act(loadSkills)();
 if (name === 'files') act(loadVFS)();
 if (['status', 'capabilities', 'bot-profiles'].includes(name)) act(loadStatus)();
 if (name === 'jobs') act(loadJobs)();
 if(name==='tasks'&&snapshot)act(async()=>{await fetchList('tasks','first');renderTasks(snapshot.data.tasks||[]);pager('tasks',$('task-list').closest('.table-scroll'))})();
 if (name === 'behaviour') act(loadBehaviour)();
 if (name === 'people' && snapshot) pager('users',$('user-list').closest('.table-scroll'));
 if (name === 'profiles') {
  if(snapshot)pager('users',$('profile-list'));
  const user = profileUser || snapshot?.data.users?.[0];
  if (user && matchMedia('(min-width: 821px)').matches) act(() => selectUserProfile(user))();
 }
}
function renderMode(){const modes=[['oidc',snapshot.mock_oidc,'Mock OIDC','OIDC'],['telegram',snapshot.mock_telegram,'Local Telegram','Telegram'],['llm',snapshot.mock_llm,'Mock LLM','LLM']];reconcile($('mode'),modes.map(([key,mock,text,live])=>keyed(element('span',mock?text:live,'pill'+(mock?' mock':'')),'mode/'+key,{mock,text,live})))}
let refreshPromise=null;
function refresh(){
 if(refreshPromise)return refreshPromise;
 const requestedTab=activeTabName;
 refreshPromise=(async()=>{snapshot=await api('/api/state');csrf=snapshot.csrf;$('identity').textContent=`Signed in · ${snapshot.group}`;renderMode();await Promise.all(['bots','chats','tasks','users','deliveries','tools','audit','jobs'].map(kind=>fetchList(kind)));if(activeTabName!==requestedTab)return;renderPaged();$('last-updated').textContent='Updated '+new Date().toLocaleTimeString(undefined,{hour:'2-digit',minute:'2-digit'});if(selected&&activeTabName==='conversations')await loadContext(true);})().finally(()=>{refreshPromise=null});
 return refreshPromise;
}
async function refreshVisible(){
 if(!snapshot)return refresh();
 const requestedTab=activeTabName;
 if(['status','capabilities','bot-profiles'].includes(requestedTab))await loadStatus();
 else if(requestedTab==='mcp')await loadMCP();
 else if(requestedTab==='knowledge')await loadMemory();
 else if(requestedTab==='skills')await loadSkills();
 else if(requestedTab==='files')await loadVFS();
 else if(requestedTab==='profiles')await loadUserProfile();
 else if(['settings','instructions','shared','tool-limits','chat-settings'].includes(requestedTab))await runtimeStatus();
 else if(requestedTab==='jobs')await loadJobs();
 else if(requestedTab==='behaviour')await loadBehaviour();
 else return refresh();
 if(activeTabName!==requestedTab)return;
 $('last-updated').textContent='Updated '+new Date().toLocaleTimeString(undefined,{hour:'2-digit',minute:'2-digit'});
}
function botLabel(scope) {
 const b = (snapshot?.data.bots || []).find(b => b.agent_id === scope.agent_id && String(b.bot_id) === String(scope.bot_id));
 return ConversationModel.label({...b, ...scope});
}
const conversationKey = ConversationModel.key;
function rememberedBot(key) { try { return localStorage.getItem('conversation-bot/' + key); } catch { return null; } }
async function selectConversation(scope) {
 if (!scope) return;
 selected = scope;
 try { localStorage.setItem('conversation-bot/' + conversationKey(scope), String(scope.bot_id)); } catch {}
 historyCursor = ''; historyStack = []; historyNext = '';
 $('history').replaceChildren(element('p', 'Loading messages…', 'empty'));
 renderHistoryPager();
 document.body.classList.add('chat-open');
 render();
 await loadContext();
}
function renderConversationBot() {
 const peers = selected ? (snapshot?.data.chats || []).filter(c => conversationKey(c) === conversationKey(selected)) : [];
 $('conversation-bot-control').hidden = peers.length < 2;
 syncOptions($('conversation-bot'), peers.map(c => [String(c.bot_id), botLabel(c) + (c.blocked ? ' · Blocked' : '')]), selected ? String(selected.bot_id) : undefined);
 if (selected) $('conversation-bot').value = String(selected.bot_id);
}
$('conversation-bot').onchange = act(async () => {
 const peers = (snapshot?.data.chats || []).filter(c => selected && conversationKey(c) === conversationKey(selected));
 await selectConversation(ConversationModel.choose(peers, $('conversation-bot').value));
});
const initials=t=>{const s=String(t||'?').trim();return s.startsWith('-')?'#':(s[0]||'?').toUpperCase()};
function render(){
 const d=snapshot.data,chats=d.chats||[],bots=d.bots||[],users=d.users||[],filter=$('chat-search').value.trim().toLowerCase();
 const groups = ConversationModel.group(chats);
 const shown = groups.filter(g => !filter || g.scopes.some(c => `${c.title || ''} ${c.chat_id} ${c.bot_id} ${c.kind || ''} ${botLabel(c)}`.toLowerCase().includes(filter)));
 const chatNodes = shown.map(group => {
  const active = !!selected && conversationKey(selected) === group.key;
  const chat = ConversationModel.choose(group.scopes, active ? selected.bot_id : rememberedBot(group.key));
  const box = element('button', undefined, 'chat' + (active ? ' selected' : '')); box.type = 'button';
  const av = element('span', initials(chat.title || chat.chat_id), 'avatar'); av.dataset.kind = chat.kind || '';
  const main = element('div', undefined, 'chat-main'), title = element('div', undefined, 'chat-title');
  title.append(element('span', chat.title || String(chat.chat_id)));
  const blocked = group.scopes.filter(c => c.blocked).length;
  if (blocked) title.append(badge(blocked === group.scopes.length ? 'Blocked' : 'Partly blocked', true));
  const kind = chat.kind === 'private' ? 'Direct message' : ['group', 'supergroup'].includes(chat.kind) ? 'Group' : 'Conversation';
  const subtitle = `${kind}${chat.thread_id ? ' · Topic ' + chat.thread_id : ''} · ${group.scopes.length === 1 ? botLabel(chat) : group.scopes.length + ' bots'}`;
  main.append(title, element('div', subtitle, 'chat-sub')); box.append(av, main);
  box.onclick = act(() => selectConversation(chat));
  return keyed(box, 'conversation/' + group.key, {scopes: group.scopes, active, bot: chat.bot_id, subtitle});
 });
 reconcile($('chat-list'),chatNodes,!chats.length?(snapshot.mock_telegram?'No conversations yet. Send a local test event to start one.':'No conversations yet. They appear after the first message to a connected bot.'):'No conversations match the search.');
 $('demo-open').hidden=!snapshot.mock_telegram;
 const botOptions=bots.map(b=>[String(b.bot_id),`${b.agent_id} / bot ${b.bot_id}`]),botScopeOptions=bots.map(b=>[`${b.agent_id}/${b.bot_id}`,`${botLabel(b)} · ${b.agent_id}`]);syncOptions($('demo-bot'),botOptions);syncOptions($('bot-prompt-scope'),botScopeOptions);syncOptions($('skill-bot'),botScopeOptions);syncOptions($('limits-bot'),botScopeOptions);
 const behaviorSeen=new Set(),behaviorOptions=[];for(const c of chats){const key=chatBehaviorKey(c);if(!behaviorSeen.has(key)){behaviorSeen.add(key);behaviorOptions.push([key,`${c.title||'Chat '+c.chat_id} · ${botLabel(c)}`])}}syncOptions($('chat-behavior-scope'),behaviorOptions,selected?chatBehaviorKey(selected):undefined);
 const chatOptions=chats.map(c=>[scopeKey(c),`${c.title||c.chat_id} · ${botLabel(c)}${c.thread_id?' · topic '+c.thread_id:''}`]),memoryOptions=chats.map(c=>[scopeKey(c),`${c.title||c.chat_id} · ${botLabel(c)}`]);syncOptions($('task-scope'),chatOptions);syncOptions($('tasks-context'),[['','All conversations'],...chatOptions]);syncOptions($('memory-scope'),memoryOptions,selected?scopeKey(selected):undefined);syncOptions($('vfs-scope'),memoryOptions);
 const userOptions=users.map(u=>[String(u.user_id),`${u.name||u.username||'User'}${u.username?' · @'+u.username:''}`]);syncOptions($('task-user'),userOptions);
 const agents=[...new Set(bots.map(b=>b.agent_id))];syncOptions($('knowledge-agent'),agents.map(a=>[a,a]));if(behaviourData.length)renderBehaviour();
 if(selected){const current=chats.find(c=>scopeKey(c)===scopeKey(selected));if(current)selected=current;renderScopeActions()}
 renderConversationBot();
 renderTasks(d.tasks||[]);renderPeople(users);renderDeliveries(d.deliveries||[]);renderDead(d.dead||[]);$('queue-status').textContent=(d.queue||[]).map(q=>`${q.status}: ${q.count}`).join(' · ')||'Queue is empty';
}
function renderScopeActions(){const box=$('scope-actions');if(!selected){box.replaceChildren();return}const chat=selected,key='conversation-actions/'+scopeKey(chat),signature=JSON.stringify({key,blocked:chat.blocked});if(box.firstElementChild?.dataset.uiSignature===signature)return;const menu=actionMenu('Conversation actions',[{label:'Reply rules',action:()=>tab('chat-settings')},{label:'Conversation memory',action:()=>{$('memory-scope').value=scopeKey(chat);tab('knowledge')}},{label:'Files',action:()=>{selected=chat;tab('files')}},{label:'Scheduled tasks',action:()=>{selected=chat;tab('tasks')}},{label:chat.blocked?'Unblock conversation':'Block conversation',danger:!chat.blocked,action:async()=>{if(!chat.blocked&&!(await confirmAsync('Block this conversation?','The bot will stop replying here until it is unblocked. Pending tasks are paused.','Block')))return;await api('/api/chat-block','POST',{agent_id:chat.agent_id,bot_id:chat.bot_id,chat_id:chat.chat_id,blocked:!chat.blocked});await refresh()}}]);menu.dataset.uiKey=key;menu.dataset.uiSignature=signature;box.replaceChildren(menu)}
const deliveryState=item=>item.resolution==='confirm'?'Verified':item.resolution==='dismiss'?'Closed':({sent:'Sent',sending:'Sending',uncertain:'Needs review'}[item.state]||item.state);
function conversationDeliveryIndicator(item){if(item.state==='sent'&&!item.resolution){const checks=element('span','✓✓','delivery-checks');checks.setAttribute('aria-label','Sent');checks.title='Sent';return checks}return badge(deliveryState(item),!item.resolution&&item.state!=='sent')}
function deliveryMenu(item){if(!item)return null;const actions=[];if(!item.resolution&&['sending','uncertain'].includes(item.state))actions.push({label:'Resolve delivery',action:()=>resolveOutcome(item,'delivery:'+item.part)});if(item.message_id&&item.state==='sent'){actions.push({label:'Edit message',action:async()=>{const text=await ask({title:'Edit message',message:'The new text replaces this message in Telegram.',ok:'Queue edit',input:item.text});if(text){await api('/api/message-action','POST',{agent_id:item.agent_id,bot_id:item.bot_id,chat_id:item.chat_id,thread_id:item.thread_id||0,message_id:item.message_id,action:'edit',text});notice('Edit queued.')}}},{label:'Delete message',danger:true,action:async()=>{if(await confirmAsync('Delete this message?','It will be removed from the Telegram chat for everyone.','Delete')){await api('/api/message-action','POST',{agent_id:item.agent_id,bot_id:item.bot_id,chat_id:item.chat_id,thread_id:item.thread_id||0,message_id:item.message_id,action:'delete',text:''});notice('Deletion queued.')}}})}return actions.length?actionMenu('Message actions',actions):null}
async function loadContext(preservePosition=false){
 if(!selected)return;const requestedTab=activeTabName,requestedScope=scopeKey(selected),requestedCursor=historyCursor,h1=$('scope-heading'),meta=selected.thread_id?`Topic ${selected.thread_id} · ${botLabel(selected)}`:`${selected.kind==='private'?'Direct message':'Group'} · ${botLabel(selected)}`;
 const headingSignature=`${selected.title}|${meta}`;if(h1.dataset.uiSignature!==headingSignature){h1.replaceChildren(element('span',selected.title||String(selected.chat_id)),element('small',meta));h1.dataset.uiSignature=headingSignature}renderScopeActions();
 const [d,h]=await Promise.all([api('/api/context?'+params(selected)),api('/api/lists/history?'+params(selected)+'&limit=50&cursor='+encodeURIComponent(historyCursor))]);if(activeTabName!==requestedTab||!selected||scopeKey(selected)!==requestedScope||historyCursor!==requestedCursor)return;
 const hist=$('history'),mobile=matchMedia('(max-width: 820px)').matches,scroll={top:hist.scrollTop,atBottom:hist.scrollHeight-hist.clientHeight-hist.scrollTop<24,windowY:window.scrollY,windowAtBottom:window.innerHeight+window.scrollY>=document.documentElement.scrollHeight-24};d.Messages=(h.items||[]).reverse();historyNext=h.next_cursor;renderHistoryPager();
 const deliveries=(snapshot.data.deliveries||[]).filter(x=>x.agent_id===selected.agent_id&&String(x.bot_id)===String(selected.bot_id)&&String(x.chat_id)===String(selected.chat_id)&&(selected.is_forum?String(x.thread_id||0)===String(selected.thread_id||0):true)),delivered=new Set(),nodes=[];
 for(const m of d.Messages||[]){const delivery=m.role==='assistant'?deliveries.find(x=>x.message_id&&String(x.message_id)===String(m.message_id)):null;if(delivery)delivered.add(`${delivery.job_id}/${delivery.part}`);const box=element('div',undefined,'message '+m.role),who=m.role==='assistant'?'Bot':m.sender_chat_id?m.name||`Sender chat ${m.sender_chat_id}`:m.name||(m.username?'@'+m.username:`User ${m.user_id}`),sender=m.role==='assistant'?'':`${m.is_bot?' · bot':''}${m.sender_role&&m.sender_role!=='user'?' · '+m.sender_role:''}`,time=element('small',`${who}${sender} · ${fmtTime(m.sent_at)}`,'message-meta');if(delivery)time.append(conversationDeliveryIndicator(delivery));box.append(time,element('div',m.text,'message-body'));if(m.media_text){const media=element('details',undefined,'media-description');media.append(element('summary','Image description'),element('p',m.media_text));box.append(media)}const menu=deliveryMenu(delivery);if(menu)box.append(menu);nodes.push(keyed(box,`message/${m.role}/${m.message_id}`,{m,delivery}))}
 for(const item of deliveries){if(delivered.has(`${item.job_id}/${item.part}`)||item.state==='sent')continue;const box=element('div',undefined,'message assistant pending'),metaLine=element('small',fmtTime(item.updated_at||Date.now()),'message-meta');metaLine.append(badge(deliveryState(item),true));box.append(metaLine,element('div',item.text,'message-body'));const menu=deliveryMenu(item);if(menu)box.append(menu);nodes.push(keyed(box,`delivery/${item.job_id}/${item.part}`,item))}
 reconcile(hist,nodes,'No messages yet. New messages will appear here.');if(!nodes.length)return;if(!mobile)restoreScroll(hist,!preservePosition||scroll.atBottom?hist.scrollHeight:hist.scrollTop);else if(!preservePosition)requestAnimationFrame(()=>hist.lastElementChild?.scrollIntoView({block:'end',behavior:'auto'}));else if(scroll.windowAtBottom)window.scrollTo({top:document.documentElement.scrollHeight,behavior:'instant'});
}
function renderTasks(tasks){const nodes=tasks.map(t=>{const row=element('tr'),chat=(snapshot.data.chats||[]).find(c=>scopeKey(c)===scopeKey(t)),user=(snapshot.data.users||[]).find(u=>String(u.user_id)===String(t.user_id)&&u.agent_id===t.agent_id);cell(row,compactText(t.prompt,110));cell(row,`${chat?.title||t.chat_id} · ${botLabel(t)} · ${user?.name||user?.username||'User '+t.user_id}`);const when=element('div',t.active?fmtTime(t.run_at):'Not scheduled');if(t.active)when.append(element('small',Intl.DateTimeFormat().resolvedOptions().timeZone));if(t.interval_ms)when.append(element('small',humanInterval(t.interval_ms)));cell(row,when);const state=element('div');state.append(badge(t.active?'Enabled':'Inactive',!t.active));if(t.last_job_id){state.append(button(`Last run: ${t.last_job_status}`,()=>openJob(t.last_job_id),'quiet'),element('small',fmtTime(t.last_job_at)));if(t.last_job_failure)state.append(element('small',failureLabel({failure_class:t.last_job_failure})))}else state.append(element('small','No execution recorded'));cell(row,state);cell(row,actionMenu('Task actions',[{label:'Edit task',action:()=>editTask(t)},{label:'Delete task',danger:true,action:async()=>{if(await confirmAsync('Delete this scheduled task?','The task and its future schedule will be removed.','Delete')){await api('/api/tasks','DELETE',{id:t.id,version:t.version});notice('Task deleted.');await refresh()}}}]));return keyed(row,`task/${t.id}`,{t,chat:chat?.title,user:user?.name||user?.username})});reconcile($('task-list'),nodes,'No tasks yet. Ask the agent for a reminder or create one here.',5)}
let editingTaskScope=null;
function editTask(t){editingTaskScope=t?{agent_id:t.agent_id,bot_id:t.bot_id,chat_id:t.chat_id,thread_id:t.thread_id||0}:null;if(t&&!Array.from($('task-scope').options).some(o=>o.value===scopeKey(t))){const o=element('option',`${t.chat_id} / bot ${t.bot_id}`);o.value=scopeKey(t);$('task-scope').append(o)}$('task-form-title').textContent=t?'Edit task':'New task';$('task-id').value=t?.id||'';$('task-version').value=t?.version||0;if(t)$('task-scope').value=scopeKey(t);else if(selected&&Array.from($('task-scope').options).some(o=>o.value===scopeKey(selected)))$('task-scope').value=scopeKey(selected);const userID=String(t?.user_id||snapshot.data.users?.[0]?.user_id||501);if(!Array.from($('task-user').options).some(o=>o.value===userID)){const o=element('option',`User ${userID}`);o.value=userID;$('task-user').append(o)}$('task-user').value=userID;$('task-prompt').value=t?.prompt||'';const at=new Date(t?.run_at||Date.now()+60000);$('task-at').value=new Date(at.getTime()-at.getTimezoneOffset()*60000).toISOString().slice(0,16);const minutes=(t?.interval_ms||0)/60000;const preset=['0','1440','10080'].includes(String(minutes))?String(minutes):'custom';$('task-repeat').value=preset;$('task-interval').value=minutes||60;$('task-custom-row').hidden=preset!=='custom';$('task-active').checked=t?.active??true;sheet('task-sheet',true);$('task-prompt').focus()}
function renderPeople(users){const rows=[],profiles=[];for(const u of users){const key=`${u.agent_id}/${u.user_id}`,row=element('tr'),person=element('div',u.name||'Unknown person');if(u.username)person.append(element('small','@'+u.username));if(u.is_bot)person.append(badge('Bot',false,'info'));cell(row,person);cell(row,String(u.user_id)).classList.add('mono');cell(row,u.agent_id);const {wrap,select:role}=select([['reader','Reader'],['user','User']],roleDrafts.get(key)?.role||u.role||'user');role.setAttribute('aria-label',`Access level for ${u.name||u.user_id}`);const save=button('Save role',async()=>{await api('/api/user-role','POST',{agent_id:u.agent_id,user_id:u.user_id,role:roleDrafts.get(key)?.role||role.value,version:roleDrafts.get(key)?.version||u.version});roleDrafts.delete(key);notice('Role saved.');await refresh()},'');save.hidden=!roleDrafts.has(key);role.onchange=()=>{roleDrafts.set(key,{role:role.value,version:u.version});save.hidden=false};const controls=element('div',undefined,'actions');controls.append(wrap,save);cell(row,controls);const blockCell=element('div',undefined,'actions');blockCell.append(badge(u.blocked?'Blocked':'Allowed',u.blocked));blockCell.append(actionMenu('Access actions',[{label:u.blocked?'Unblock person':'Block person',danger:!u.blocked,action:async()=>{if(!u.blocked&&!(await confirmAsync(`Block ${u.name||u.user_id}?`,'This applies across every bot and conversation. Pending tasks are paused and queued work is retired.','Block')))return;await api('/api/user-block','POST',{agent_id:u.agent_id,user_id:u.user_id,blocked:!u.blocked});await refresh()}}]));cell(row,blockCell);rows.push(keyed(row,`person/${key}`,{u,draft:roleDrafts.get(key)}));const profile=button('',()=>selectUserProfile(u),'');profile.dataset.profileKey=key;profile.classList.toggle('selected',profileUser&&key===`${profileUser.agent_id}/${profileUser.user_id}`);profile.append(element('span',initials(u.name||u.username||u.user_id),'avatar'),element('span',u.name||u.username||`User ${u.user_id}`,'profile-name'),element('small',`${u.is_bot?'Bot · ':''}${u.username?'@'+u.username+' · ':''}${u.agent_id}`));profiles.push(keyed(profile,`profile/${key}`,{u,selected:profile.classList.contains('selected')}))}reconcile($('user-list'),rows,'People appear after their first message.',5);reconcile($('profile-list'),profiles,'People appear after their first message.');if(!$('profiles').hidden&&users.length){const current=users.find(u=>profileUser&&`${u.agent_id}/${u.user_id}`===`${profileUser.agent_id}/${profileUser.user_id}`);if(current)profileUser=current;else if(matchMedia('(min-width: 821px)').matches)void selectUserProfile(users[0])}}
const failureLabels={llm_timeout:'Model timed out',llm_429:'Model rate limit',llm_http_5xx:'Model unavailable',llm_http_4xx:'Model rejected request',llm_network:'Model connection failed',llm_truncated:'Model output truncated',llm_invalid:'Invalid model response',llm_budget:'Model context too large',embedding_timeout:'Memory processing timed out',embedding_failed:'Memory processing failed',mcp_timeout:'Tool timed out',mcp_failed:'Tool failed',quota:'Quota reached',budget:'Operation limit reached',panic:'Worker panic',job_timeout:'Job timed out',canceled:'Job canceled',lease_lost:'Worker lease lost',handler_error:'Worker error',other:'Worker error'};
const failureLabel=item=>failureLabels[item?.failure_class]||item?.failure_class?.replaceAll('_',' ')||'Unknown failure';
function renderDead(items){const nodes=items.map(item=>{const row=element('tr'),job=element('div',`Job ${item.id}`);job.append(element('small',`${item.kind} · ${failureLabel(item)}`));cell(row,job);cell(row,jobScopeLabel(item));cell(row,`${item.attempts} of ${item.max_attempts}`);cell(row,item.updated_at?fmtTime(Number(item.updated_at)):'');cell(row,actionMenu('Job actions',[{label:'Replay job',action:async()=>{if(await confirmAsync(`Replay job ${item.id}?`,'Completed tool calls and cached results are reused. Only unfinished work runs again.','Replay')){await api('/api/queue-replay','POST',{job_id:item.id});notice('Job queued for replay.');await refresh()}}}]));return keyed(row,`job/${item.id}`,item)});reconcile($('dead-jobs'),nodes,'No retired jobs.',5)}
function renderDeliveries(items){const nodes=items.map(item=>{const row=element('tr'),chat=(snapshot.data.chats||[]).find(c=>c.agent_id===item.agent_id&&String(c.bot_id)===String(item.bot_id)&&String(c.chat_id)===String(item.chat_id));const scope=element('div',chat?.title||`Chat ${item.chat_id}`);scope.append(element('small',botLabel(item)));cell(row,scope);const text=compactText(item.text);text.append(button(`Job ${item.job_id}`,()=>openJob(item.job_id),'quiet'));if(item.updated_at)text.append(element('small',fmtTime(item.updated_at)));if(item.message_id)text.append(element('small',`Telegram message ${item.message_id}`));cell(row,text);const actions=element('div',undefined,'actions');actions.append(badge(deliveryState(item),!item.resolution&&item.state!=='sent'));const menu=deliveryMenu(item);if(menu)actions.append(menu);cell(row,actions);return keyed(row,`delivery/${item.job_id}/${item.part}`,{item,chat:chat?.title})});reconcile($('deliveries'),nodes,'No outgoing messages yet.',3)}

const jobKindLabels={respond:'Reply to message',compact:'Memory compaction',compact_session:'Session compaction',review_behavior:'Behavior review',message_action:'Message action',media:'Media',failure_notice:'Failure notice'};
function jobDescription(item){
 try{const p=typeof item.payload==='string'?JSON.parse(item.payload):(item.payload||{});
  if(item.kind==='compact')return`Memory compaction through message #${p.through_id}`;
  if(item.kind==='review_behavior')return'Behavior review for compaction';
  if(item.kind==='respond'&&p.task_id)return`Scheduled task: ${p.task_id}`;
  if(item.kind==='respond'&&p.prompt){const t=String(p.prompt);return t.length>80?t.slice(0,80)+'…':t}
  if(item.kind==='message_action')return`${p.action==='edit'?'Edit':'Delete'} message #${p.message_id}`;
  if(item.kind==='media')return`Describe media for message #${p.message_id}`;
  if(item.kind==='failure_notice')return'Failure notification';
 }catch{}
 return jobKindLabels[item.kind]||item.kind;
}
function renderJobs(items){
 const kind=$('jobs-kind').value,status=$('jobs-status').value;
 $('jobs-clear').disabled = !kind && !status;
 const filtered=items.filter(i=>(!kind||i.kind===kind)&&(!status||i.status===status));
 const nodes=filtered.map(item=>{
  const row=element('tr');
  const jobCell=element('div');jobCell.append(button(`Job ${item.id}`,()=>openJob(item.id),'quiet job-link'));jobCell.append(element('small',jobKindLabels[item.kind]||item.kind));cell(row,jobCell);
  cell(row,jobScopeLabel(item));
  const statusBadge=element('span');statusBadge.append(badge(item.status,item.status==='dead'||item.status==='retry'));if(item.scope_paused)statusBadge.append(badge('paused',true,'warn'));cell(row,statusBadge);
  const desc=element('div',jobDescription(item));
  if(item.phase)desc.append(element('small',item.phase));
  if(item.failure_class)desc.append(element('small',`${item.status==='completed'?'Previous attempt: ':''}${failureLabel(item)}`));
  if(item.status==='leased'&&item.lease_until){const rem=Math.round((Number(item.lease_until)-Date.now())/1000);desc.append(element('small',rem>0?`lease ${rem}s`:'lease expired'))}
  desc.append(element('small',`${item.attempts}/${item.max_attempts} attempts`));
  cell(row,desc);
  cell(row,item.created_at?fmtTime(Number(item.created_at)):'');
  const scope={agent_id:item.agent_id,bot_id:item.bot_id,chat_id:item.chat_id};
  const acts=[];
  if(item.status==='dead')acts.push({label:'Replay job',action:async()=>{if(await confirmAsync(`Replay job ${item.id}?`,'Completed steps are reused; only unfinished work runs again.','Replay')){await api('/api/queue-replay','POST',{job_id:item.id});notice('Job queued for replay.');await loadJobs()}}});
  if(item.status==='pending'||item.status==='retry')acts.push({label:'Run next',action:async()=>{await api('/api/queue-boost','POST',{job_id:item.id});notice('Job boosted to front of queue.');await loadJobs()}});
  if(item.status==='pending'||item.status==='retry')acts.push({label:'Cancel job',action:async()=>{if(await confirmAsync(`Cancel job ${item.id}?`,'The job is marked cancelled and will not run again.','Cancel')){await api('/api/queue-cancel','POST',{job_id:item.id});notice('Job cancelled.');await loadJobs()}}});
  if(!item.scope_paused&&(item.status==='pending'||item.status==='retry'||item.status==='leased'))acts.push({label:'Pause scope',action:async()=>{if(await confirmAsync(`Pause scope (bot ${item.bot_id}, chat ${item.chat_id})?`,'No new jobs will be claimed from this scope until resumed.','Pause')){await api('/api/queue-pause','POST',scope);notice('Scope paused.');await loadJobs()}}});
  if(item.scope_paused)acts.push({label:'Resume scope',action:async()=>{await api('/api/queue-resume','POST',scope);notice('Scope resumed.');await loadJobs()}});
  cell(row,acts.length?actionMenu('Job actions',acts):'');
  return keyed(row,`job/${item.id}`,{id:item.id,status:item.status,scope_paused:!!item.scope_paused,attempts:item.attempts,failure_class:item.failure_class||'',phase:item.phase||'',lease_until:item.lease_until||0,updated_at:item.updated_at});
 });
 reconcile($('jobs-list'),nodes,filtered.length===0&&(kind||status)?'No jobs match the filter.':'No jobs yet.',6);
}
function renderBacklog(rows){
 const nodes=rows.map(row=>{
  const tr=element('tr');
  cell(tr,`${row.agent_id} · bot ${row.bot_id} · chat ${row.chat_id}`);
  cell(tr,row.pending||'—');
  const leasedCell=element('span',row.leased||'—');if(row.active_phase&&row.leased)leasedCell.append(element('small',` · ${row.active_phase}`));cell(tr,leasedCell);
  cell(tr,row.retry||'—');
  cell(tr,row.oldest_pending_ms?fmtTime(Number(row.oldest_pending_ms)):'—');
  const st=element('span');if(row.scope_paused)st.append(badge('paused',true,'warn'));cell(tr,st);
  const scope={agent_id:row.agent_id,bot_id:row.bot_id,chat_id:row.chat_id};
  const acts=[];
  if(!row.scope_paused)acts.push({label:'Pause scope',action:async()=>{if(await confirmAsync(`Pause scope (bot ${row.bot_id}, chat ${row.chat_id})?`,'No new jobs will be claimed from this scope until resumed.','Pause')){await api('/api/queue-pause','POST',scope);notice('Scope paused.');await loadJobs()}}});
  else acts.push({label:'Resume scope',action:async()=>{await api('/api/queue-resume','POST',scope);notice('Scope resumed.');await loadJobs()}});
  acts.push({label:'Cancel all pending',action:async()=>{if(await confirmAsync(`Cancel all pending jobs (bot ${row.bot_id}, chat ${row.chat_id})?`,'All pending and retry jobs in this scope will be cancelled.','Cancel all')){const r=await api('/api/queue-cancel-bulk','POST',scope);notice(`Cancelled ${r.cancelled} job(s).`);await loadJobs()}}});
  cell(tr,actionMenu('Scope actions',acts));
  return keyed(tr,`backlog/${row.agent_id}/${row.bot_id}/${row.chat_id}`,row);
 });
 reconcile($('queue-backlog'),nodes,'No active scopes.',7);
}
async function loadJobs(){
 const [,backlog]=await Promise.all([fetchList('jobs'),api('/api/queue/backlog').catch(()=>[])]);
 renderBacklog(backlog||[]);
 renderJobs(snapshot.data.jobs||[]);
 pager('jobs',$('jobs-list').closest('.table-scroll'));
 labelTables();
}
// Settings are grouped by key prefix into inset lists; Save appears once a value changes.
const settingGroups={agent_id:'General',log_level:'General',bots:'Bots',limits:'Limits',llm:'Language model',memory:'Memory',observability:'Observability',telegram:'Telegram',quotas:'Quotas'};
const groupOf=name=>settingGroups[name]||settingGroups[name.split('.')[0]]||'Other';
const settingLabel=name=>{const key=name.split('.').at(-1).replaceAll('_',' ');return key.charAt(0).toUpperCase()+key.slice(1)};
const settingHints={agent_id:'Identifies the agent whose bots and conversations this process serves.',log_level:'Logging detail: debug, info, warn or error. Debug increases log volume.','limits.active_tasks_per_user':'Maximum active scheduled tasks owned by one user; 0 disables the limit.','limits.compaction_session_chars':'Character budget for the short-term memory summary.','limits.compaction_session_threshold':'New messages required before updating the short-term summary.'};
const settingHint=name=>settingHints[name]||(name==='limits.compaction_min_messages'?'Minimum new messages required before compaction.':name.includes('timeout')?'Maximum wait before the operation fails.':name.includes('bytes')?'Maximum allowed size in bytes.':name.includes('concurrency')?'Maximum number of simultaneous operations.':name.includes('model')?'Model identifier used by the configured provider.':name.includes('endpoint')?'Service endpoint URL.':name.includes('interval')||name.includes('window')||name.includes('poll')||name.includes('lease')?'Duration such as 30s, 5m or 1h.':name.includes('quota')||name.includes('calls_per')?'Usage limit; 0 disables the limit.':name.includes('rounds')||name.includes('messages')||name.includes('tokens')?'Maximum count for one operation.':'Inherited unless overridden in this scope. Changes apply to running replicas; consult the configuration reference for this advanced field.');
async function loadSettings(){const rows=(await api('/api/settings?scope='+$('settings-scope').value)).filter(s=>s.name!=='mcp.servers').sort((a,b)=>a.name.localeCompare(b.name));const filter=$('settings-search').value.trim().toLowerCase();const groups=new Map();for(const s of rows){const searchable=`${s.name} ${settingLabel(s.name)} ${settingHint(s.name)}`.toLowerCase();if(filter&&!searchable.includes(filter))continue;const g=groupOf(s.name);if(!groups.has(g))groups.set(g,[]);groups.get(g).push(s)}const nodes=[];
for(const [group,items] of groups){const wrap=element('details',undefined,'settings-group');wrap.open=!!filter;const title=element('summary',undefined,'card-title');title.append(element('span',group),element('small',`${items.filter(s=>s.overridden).length} overridden`));const card=element('div',undefined,'card');for(const setting of items){const row=element('div',undefined,'setting');const name=element('label',settingLabel(setting.name),'name');name.append(element('small',settingHint(setting.name),'setting-help'),element('small',setting.name,'setting-key'));row.append(name);const value=element('div',setting.secret?'Protected value':`Effective: ${setting.effective_value||'—'} · ${setting.source||'configuration'}`,'value');if(setting.overridden)value.append(badge('Override',false,'info'));row.append(value);const input=element('input');input.type=setting.secret?'password':'text';const initial=setting.secret?'':(setting.overridden?setting.override_value:setting.effective_value);input.value=initial;input.autocomplete='off';input.id='setting-input/'+setting.scope+'/'+setting.name;name.htmlFor=input.id;input.placeholder=setting.secret?'Enter replacement secret':'New value';row.append(input);const actions=element('div',undefined,'actions');const save=button('Save',async()=>{await api('/api/settings','POST',{scope:setting.scope,name:setting.name,value:input.value,version:setting.version});notice('Saved. Applying automatically…');await loadSettings()},'');save.hidden=true;input.oninput=()=>{const dirty=input.value!==initial;save.hidden=!dirty;row.classList.toggle('dirty',dirty)};input.onkeydown=e=>{if(e.key==='Enter'&&!save.hidden){e.preventDefault();save.click()}if(e.key==='Escape'){input.value=initial;input.oninput()}};actions.append(save);if(setting.overridden)actions.append(button('Reset',async()=>{if(!(await confirmAsync(`Reset ${settingLabel(setting.name)}?`,'The saved override is removed and the configured value applies.','Reset')))return;await api('/api/settings','DELETE',{scope:setting.scope,name:setting.name,version:setting.version});notice('Override removed. Applying configured value…');await loadSettings()}));row.append(actions);card.append(row)}wrap.append(title,card);nodes.push(keyed(wrap,'settings-group/'+group,items))}reconcile($('settings-list'),nodes,filter?'No settings match the search.':'No editable settings in this scope.')}
let settingsSearchTimer;$('settings-search').oninput=()=>{clearTimeout(settingsSearchTimer);settingsSearchTimer=setTimeout(act(loadSettings),120)};
$('chat-search').oninput=()=>{if(snapshot)render()};
function updateBotPromptState(){const value=$('bot-prompt').value,dirty=value!==botPromptInitial;$('bot-prompt-state').textContent=dirty?'Unsaved changes':'Saved';$('bot-prompt-state').classList.toggle('dirty',dirty);$('bot-prompt-count').textContent=`${value.length.toLocaleString()} / 16,000`;$('prompt-save').disabled=!dirty}
async function loadBotPrompt(){const [agentID,botID]=($('bot-prompt-scope').value||'').split('/');if(!agentID||!botID)return;const q=new URLSearchParams({agent_id:agentID,bot_id:botID,chat_id:0,thread_id:0});const value=await api('/api/prompt?'+q);if($('bot-prompt-scope').value!==`${agentID}/${botID}`)return;$('bot-prompt').value=value.prompt;botPromptInitial=value.prompt;setText($('prompt-source'),value.preview_error||`Source: ${value.prompt_source}. The editor contains only the bot override.`);setText($('effective-prompt'),value.effective_prompt||'Unavailable');updateBotPromptState()}
async function loadBotLimits() {
 const [agent_id, bot_id] = $('limits-bot').value.split('/');
 if (!agent_id || !bot_id) return;
 const value = await api('/api/prompt?' + new URLSearchParams({agent_id, bot_id, chat_id: 0, thread_id: 0}));
 $('bot-tool-rounds').value = value.tool_rounds || 0;
 $('bot-tool-calls').value = value.tool_calls || 0;
 botLimitDefaults=value;renderEffectiveLimits();
}
$('limits-bot').onchange = act(loadBotLimits);
async function loadChatBehavior(){const key=$('chat-behavior-scope').value,chat=(snapshot?.data.chats||[]).find(c=>chatBehaviorKey(c)===key);const form=$('chat-behavior-form');if(!chat){form.querySelectorAll('select,input,button').forEach(e=>e.disabled=true);return}form.querySelectorAll('select,input,button').forEach(e=>e.disabled=false);const value=await api('/api/chat-behavior?'+params(chat));chatBehaviorVersion=value.version;$('chat-group-response').value=value.group_response;$('chat-respond-bots').checked=value.respond_to_bots;$('chat-loop-protection').checked=value.loop_protection;$('chat-allow-skip').checked=value.allow_skip;$('chat-tool-rounds').value=value.chat_tool_rounds||0;$('chat-tool-calls').value=value.chat_tool_calls||0;$('chat-auto-corrections').checked=value.auto_approve_corrections;const limits=await api('/api/prompt?'+params(chat));if($('chat-behavior-scope').value===key){chatLimitDefaults=limits;renderEffectiveLimits()}}
function updateKnowledgeState(){const value=$('knowledge-text').value,dirty=value!==knowledgeInitial;$('knowledge-state').textContent=dirty?'Unsaved changes':'Saved';$('knowledge-state').classList.toggle('dirty',dirty);$('knowledge-count').textContent=`${value.length.toLocaleString()} / 16,000`;$('knowledge-save').disabled=!dirty}
async function loadKnowledge(){const id=$('knowledge-agent').value;if(!id)return;const value=await api('/api/knowledge?agent_id='+encodeURIComponent(id));$('knowledge-text').value=value.content;knowledgeInitial=value.content;knowledgeVersion=value.version;updateKnowledgeState()}
function memoryAuthor(m){return m.created_by_name||(m.created_by_username?'@'+m.created_by_username:`User ${m.created_by}`)}
let profileUser=null;
async function loadUserProfile(){if(!profileUser)return;const key=`${profileUser.agent_id}/${profileUser.user_id}`;const memories=(await api('/api/user-profile?agent_id='+encodeURIComponent(profileUser.agent_id)+'&user_id='+profileUser.user_id))||[];if(!profileUser||key!==`${profileUser.agent_id}/${profileUser.user_id}`)return;const nodes=memories.map(m=>{const row=element('div',undefined,'profile-memory-item');row.append(element('p',m.content),element('small',`${m.chat_title||'Chat '+m.chat_id} · ${fmtTime(m.created_at)}`));row.append(button('Source message',()=>openSource(m,m.source_message_id),'quiet'));row.append(button('Forget',async()=>{if(!(await confirmAsync('Forget this saved fact?','It will be removed from this profile and from conversation memory. The source message stays in history.','Forget')))return;await api('/api/memory','DELETE',{agent_id:m.agent_id,bot_id:m.bot_id,chat_id:m.chat_id,thread_id:m.thread_id||0,source_message_id:m.source_message_id});notice('Saved fact removed.');await loadUserProfile()},'destructive-text quiet'));return keyed(row,`profile-memory/${m.bot_id}/${m.chat_id}/${m.thread_id||0}/${m.source_message_id}`,m)});reconcile($('user-profile-memory'),nodes,'No remembered facts yet. They appear when this person explicitly asks the bot to remember something.')}
async function selectUserProfile(user){profileUser=user;$('people-profiles-panel').classList.add('profile-open');document.querySelectorAll('#profile-list button').forEach(b=>b.classList.toggle('selected',b.dataset.profileKey===`${user.agent_id}/${user.user_id}`));const identity=$('user-profile-identity'),signature=JSON.stringify(user);if(identity.dataset.uiSignature!==signature){identity.replaceChildren(element('strong',user.name||'Unknown person'),element('small',`${user.username?'@'+user.username+' · ':''}${user.is_bot?'Bot':'User'} ${user.user_id} · ${user.agent_id}`));const telegram=element('div',undefined,'telegram-profile');telegram.append(badge(user.language_code?`Language: ${user.language_code}`:'Language unknown',false,'info'));if(user.is_bot)telegram.append(badge('Telegram bot',false,'info'));if(user.is_premium)telegram.append(badge('Telegram Premium',false,'info'));identity.append(telegram);identity.dataset.uiSignature=signature}await loadUserProfile()}
function memoryLineLabel(l){if(l.kind==='directive')return'Directive';if(l.kind==='note')return'Note';if(l.granularity==='week')return`Week of ${l.date}`;if(l.granularity==='day')return`Day ${l.date}`;return l.date}
function renderMemoryLines(scope,lines,legacy){const order={directive:0,note:1,event:2};const sorted=[...(lines||[])].filter(l=>WorkspaceModel.matchesMemory(l,$('memory-search').value,$('memory-kind').value,$('memory-since').value)).sort((a,b)=>(order[a.kind]-order[b.kind])||(a.kind==='event'?(b.date.localeCompare(a.date)||b.through_id-a.through_id):0));const nodes=sorted.map(l=>{const row=element('div',undefined,'memory-fact');const content=element('p',l.content);const meta=element('small',`${memoryLineLabel(l)}${l.kind==='event'&&l.granularity!=='event'?' · merged':''}`);const actions=element('span',undefined,'correction-actions');let date;const edit=button('Edit',()=>{const ta=element('textarea',undefined);ta.value=l.content;ta.rows=2;ta.maxLength=4000;ta.style.width='100%';content.replaceWith(ta);if(l.kind==='event'){date=element('input');date.type='date';date.value=l.date;meta.replaceWith(date)}edit.replaceWith(saveBtn,cancelBtn);ta.focus()},'quiet');const saveBtn=button('Save',async()=>{const ta=row.querySelector('textarea');if(!ta)return;const val=ta.value.trim();if(!val){notice('Content cannot be empty.');return}await api('/api/memory/line','PATCH',{agent_id:scope.agent_id,bot_id:scope.bot_id,chat_id:scope.chat_id,id:l.id,content:val,date:date?date.value:''});notice('Memory line updated.');await loadMemory()},'');const cancelBtn=button('Cancel',()=>{row.dataset.uiSignature='';return loadMemory()},'quiet');const del=button('Delete',async()=>{if(!(await confirmAsync('Delete this memory line?','It will no longer be included in future model context. The conversation history is not affected.','Delete')))return;await api('/api/memory/line','DELETE',{agent_id:scope.agent_id,bot_id:scope.bot_id,chat_id:scope.chat_id,id:l.id});notice('Memory line removed.');await loadMemory()},'destructive-text quiet');actions.append(edit,del);row.append(content,meta,actions);return keyed(row,`memory-line/${scope.bot_id}/${scope.chat_id}/${l.id}`,l)});if(legacy&&!$('memory-kind').value&&!$('memory-since').value&&legacy.toLowerCase().includes($('memory-search').value.trim().toLowerCase())){const row=element('div',undefined,'memory-fact');row.append(element('p',legacy),element('small','Summary from an earlier release; it is split into lines when the worker starts or at the next compaction.'));nodes.push(keyed(row,`memory-legacy/${scope.bot_id}/${scope.chat_id}`,{legacy}))}reconcile($('memory-lines'),nodes,'No long-term memory yet. Older messages are compacted into it automatically.')}
function renderMemoryFacts(scope,memories){const nodes=(memories||[]).filter(m=>!$('memory-kind').value&&WorkspaceModel.matchesMemory({...m,date:new Date(m.created_at).toISOString().slice(0,10)},$('memory-search').value,'',$('memory-since').value)).map(m=>{const row=element('div',undefined,'memory-fact');const content=element('p',m.content);const meta=element('small',`${memoryAuthor(m)} · ${fmtTime(m.created_at)} · source message ${m.source_message_id}`);const actions=element('span',undefined,'correction-actions');const edit=button('Edit',()=>{const ta=element('textarea',undefined);ta.value=m.content;ta.rows=3;ta.maxLength=2000;ta.style.width='100%';content.replaceWith(ta);edit.replaceWith(saveBtn,cancelBtn);ta.focus();},'quiet');const saveBtn=button('Save',async()=>{const ta=row.querySelector('textarea');if(!ta)return;const val=ta.value.trim();if(!val){notice('Content cannot be empty.');return;}await api('/api/memory','PATCH',{agent_id:scope.agent_id,bot_id:scope.bot_id,chat_id:scope.chat_id,source_message_id:m.source_message_id,content:val});notice('Fact updated.');await loadMemory()},'');const cancelBtn=button('Cancel',()=>{row.dataset.uiSignature='';return loadMemory()},'quiet');const forget=button('Forget',async()=>{if(!(await confirmAsync('Forget this saved fact?','It will no longer be included in future model context. The source message stays in conversation history.','Forget')))return;await api('/api/memory','DELETE',{agent_id:scope.agent_id,bot_id:scope.bot_id,chat_id:scope.chat_id,thread_id:0,source_message_id:m.source_message_id});notice('Saved fact removed.');await loadMemory()},'destructive-text quiet');actions.append(button('Source message',()=>openSource({...scope,thread_id:m.thread_id||0},m.source_message_id),'quiet'),edit,forget);row.append(content,meta,actions);return keyed(row,`memory/${scope.bot_id}/${scope.chat_id}/${m.source_message_id}`,m)});reconcile($('memory-facts'),nodes,'No saved facts in this conversation.')}
async function loadMemory(){const key=$('memory-scope').value;const scope=(snapshot?.data.chats||[]).find(c=>scopeKey(c)===key);if(!scope){memoryView=null;$('memory-checkpoint').textContent='No conversation selected';$('memory-pending').textContent='';reconcile($('memory-lines'),[],'No conversation selected.');reconcile($('memory-facts'),[],'No conversation selected.');return}const data=await api('/api/context?'+params(scope));if($('memory-scope').value!==key)return;const summary=data.Summary||{};$('memory-checkpoint').textContent=summary.through_id?`Covers messages through ${summary.through_at?fmtTime(summary.through_at):'#'+summary.through_id}`:'No checkpoint yet';const pending=summary.pending_count||0;$('memory-pending').textContent=`${pending.toLocaleString()} recent message${pending===1?'':'s'} not in long-term memory`;const legacy=[summary.content||'',...(data.Episodes||[]).map(e=>e.content)].filter(Boolean).join('\n\n');memoryView={scope,data,legacy};renderMemoryView()}
let behaviourData=[];
async function loadBehaviour(){const bots=snapshot?.data.bots||[];const agentID=bots[0]?.agent_id||'';if(!agentID)return;behaviourData=await api('/api/corrections/all?agent_id='+encodeURIComponent(agentID));renderBehaviour()}
function renderBehaviour(){const chats=snapshot?.data.chats||[];const chatFilter=$('behaviour-chat-filter').value,statusFilter=$('behaviour-status-filter').value;const search=$('behaviour-search').value.trim().toLowerCase();$('behaviour-clear').disabled=!chatFilter&&!statusFilter&&!search;const chatOptions=[['','All chats'],...chats.filter((c,i,a)=>a.findIndex(x=>chatBehaviorKey(x)===chatBehaviorKey(c))===i).map(c=>[chatBehaviorKey(c),`${c.title||'Chat '+c.chat_id} · ${botLabel(c)}`])];syncOptions($('behaviour-chat-filter'),chatOptions,chatFilter);const filtered=behaviourData.filter(c=>{if(chatFilter&&chatBehaviorKey(c)!==chatFilter)return false;if(statusFilter&&c.status!==statusFilter)return false;if(search&&!`${c.text} ${c.reason||''}`.toLowerCase().includes(search))return false;return true});const pending=behaviourData.filter(c=>c.status==='pending').length;const navBadge=$('behaviour-badge');if(navBadge){navBadge.textContent=pending||'';navBadge.hidden=!pending;}const labels={pending:'Pending',approved:'Approved',disabled:'Disabled'};const nodes=filtered.map(c=>{const row=element('tr');const chatObj=chats.find(ch=>chatBehaviorKey(ch)===chatBehaviorKey(c));cell(row,correctionContent(c));const evidence=element('div',c.reason||'No reason recorded.');if(c.source_message_id)evidence.append(button('Source message',()=>openSource({...c,thread_id:c.source_thread_id||0},c.source_message_id),'quiet'));else evidence.append(element('small','Source message not recorded.'));cell(row,evidence);const contextCell=element('div',`${chatObj?.title||'Chat '+c.chat_id} · ${botLabel(c)}`);if(chatObj)contextCell.append(button('Open chat',async()=>{tab('conversations');await selectConversation(chatObj)},'quiet'));cell(row,contextCell);const statusTd=cell(row,'');statusTd.append(badge(labels[c.status]||c.status,c.status==='pending',c.status==='approved'?'info':''));cell(row,fmtTime(c.created_at));const actTd=element('td',undefined,'row-actions');const doAction=(action,cls)=>button(action==='approve'?'Approve':action==='disable'?'Disable':'Delete',async()=>{if(action==='delete'&&!(await confirmAsync('Delete this correction?','It will no longer be included in the bot’s context.','Delete')))return;await api('/api/corrections','POST',{agent_id:c.agent_id,bot_id:c.bot_id,chat_id:c.chat_id,id:c.id,version:c.version,action});notice('Correction updated.');await loadBehaviour()},cls||'quiet');if(c.status!=='approved')actTd.append(doAction('approve'));if(c.status!=='disabled')actTd.append(doAction('disable'));actTd.append(doAction('delete','destructive-text quiet'));row.append(actTd);return keyed(row,`bc/${c.id}`,{c,similar:WorkspaceModel.similarCorrections(c,behaviourData)})});reconcile($('behaviour-list'),nodes,'No corrections match the selected filters.',6);labelTables()}
document.querySelectorAll('[data-tab]').forEach(b=>b.onclick=()=>{const dialog=b.closest('dialog');if(dialog?.open)dialog.close();tab(b.closest('nav.primary,.more-links') ? workspaceRoute(b.dataset.tab) : b.dataset.tab)});window.addEventListener('hashchange',()=>tab(location.hash.slice(1)||'status'));$('refresh').onclick=act(refreshVisible);$('new-task').onclick=()=>editTask(null);$('task-cancel').onclick=()=>sheet('task-sheet',false);$('knowledge-agent').onchange=act(loadKnowledge);$('knowledge-text').oninput=updateKnowledgeState;$('memory-scope').onchange=act(async()=>{selected=(snapshot?.data.chats||[]).find(c=>scopeKey(c)===$('memory-scope').value)||selected;await loadMemory()});$('bot-prompt-scope').onchange=act(loadBotPrompt);$('bot-prompt').oninput=updateBotPromptState;$('chat-behavior-scope').onchange=act(async()=>{selected=(snapshot?.data.chats||[]).find(c=>chatBehaviorKey(c)===$('chat-behavior-scope').value);await loadChatBehavior();if(selected)await loadContext()});$('behaviour-chat-filter').onchange=renderBehaviour;$('behaviour-status-filter').onchange=renderBehaviour;$('demo-open').onclick=()=>{sheet('demo-sheet',true);$('demo-text').focus()};$('more-nav').onclick=()=>sheet('more-sheet',true);$('conversation-back').onclick=()=>{document.body.classList.remove('chat-open');$('chat-search').focus()};$('task-repeat').onchange=()=>{$('task-custom-row').hidden=$('task-repeat').value!=='custom'};
$('chat-corrections-link').onclick=async()=>{const key=$('chat-behavior-scope').value;tab('behaviour');await act(async()=>{await loadBehaviour();$('behaviour-chat-filter').value=key;renderBehaviour()})()};
$('profile-back').onclick=()=>{$('people-profiles-panel').classList.remove('profile-open');$('profile-list').querySelector('button')?.focus()};
$('demo-form').onsubmit=act(async()=>{await api('/api/demo-message','POST',{bot_id:Number($('demo-bot').value),chat_id:Number($('demo-chat').value),user_id:Number($('demo-user').value),name:$('demo-name').value,username:$('demo-username').value,language_code:$('demo-language').value,is_premium:$('demo-premium').checked,is_bot:$('demo-is-bot').checked,chat_type:$('demo-chat-type').value,reply_to_message_id:Number($('demo-reply').value)||0,text:$('demo-text').value});$('demo-text').value='';$('demo-reply').value='';sheet('demo-sheet',false);notice('Event saved. The worker will process it from the queue.');await refresh()});
$('prompt-form').onsubmit=act(async()=>{const [agentID,botID]=($('bot-prompt-scope').value||'').split('/');await api('/api/prompt','POST',{agent_id:agentID,bot_id:Number(botID),prompt:$('bot-prompt').value});notice('Bot instructions saved. They apply to the next job.');await loadBotPrompt()});
$('bot-limits-form').onsubmit=act(async()=>{const [agentID,botID]=($('limits-bot').value||'').split('/');if(!agentID||!botID)throw Error('Select a bot');await api('/api/bot-tool-limits','POST',{agent_id:agentID,bot_id:Number(botID),tool_rounds:Number($('bot-tool-rounds').value)||0,tool_calls:Number($('bot-tool-calls').value)||0});notice('Bot tool limits saved. They apply to the next job.');await loadBotLimits()});
$('chat-behavior-form').onsubmit=act(async()=>{const key=$('chat-behavior-scope').value,chat=(snapshot?.data.chats||[]).find(c=>chatBehaviorKey(c)===key);if(!chat)throw Error('Select a conversation');await api('/api/chat-behavior','POST',{agent_id:chat.agent_id,bot_id:chat.bot_id,chat_id:chat.chat_id,group_response:$('chat-group-response').value,respond_to_bots:$('chat-respond-bots').checked,loop_protection:$('chat-loop-protection').checked,allow_skip:$('chat-allow-skip').checked,chat_tool_rounds:Number($('chat-tool-rounds').value)||0,chat_tool_calls:Number($('chat-tool-calls').value)||0,auto_approve_corrections:$('chat-auto-corrections').checked,version:chatBehaviorVersion});notice('Conversation behavior saved.');await loadChatBehavior()});
$('task-form').onsubmit=act(async()=>{const c=(snapshot.data.chats||[]).find(c=>scopeKey(c)===$('task-scope').value)||(editingTaskScope&&scopeKey(editingTaskScope)===$('task-scope').value?editingTaskScope:null);if(!c)throw Error('Select a conversation');const repeat=$('task-repeat').value,minutes=repeat==='custom'?Number($('task-interval').value):Number(repeat);await api('/api/tasks','POST',{id:$('task-id').value,version:Number($('task-version').value),agent_id:c.agent_id,bot_id:c.bot_id,chat_id:c.chat_id,thread_id:c.thread_id||0,user_id:Number($('task-user').value),prompt:$('task-prompt').value,run_at:new Date($('task-at').value).getTime(),interval_ms:minutes*60000,active:$('task-active').checked});sheet('task-sheet',false);notice('Task saved.');await refresh()});
$('knowledge-form').onsubmit=act(async()=>{await api('/api/knowledge','POST',{agent_id:$('knowledge-agent').value,content:$('knowledge-text').value,version:knowledgeVersion});notice('Shared knowledge saved.');await loadKnowledge()});
window.addEventListener('beforeunload',event=>{if($('knowledge-text').value!==knowledgeInitial||$('bot-prompt').value!==botPromptInitial){event.preventDefault();event.returnValue=''}});
const boot=async()=>{await refresh();tab(savedTab())};background('startup',boot);setInterval(()=>{if(document.visibilityState==='visible'&&!document.querySelector('textarea:focus,input:focus,select:focus')&&!document.querySelector('dialog[open]'))void background('refresh',refreshVisible)},8000);
document.addEventListener('keydown',e=>{if(e.key==='r'&&!e.metaKey&&!e.ctrlKey&&!e.altKey&&!e.target.closest('input,textarea,select')&&!document.querySelector('dialog[open]'))act(refreshVisible)()});
window.addEventListener('offline',()=>reportIssue('connectivity',new RequestError('Offline',{kind:'offline'}),()=>background('connectivity',refreshVisible)));
window.addEventListener('online',()=>void background('connectivity',refreshVisible));
window.addEventListener('error',event=>{if(!event.error)return;reportIssue('unexpected',event.error,()=>location.reload())});
window.addEventListener('unhandledrejection',event=>{event.preventDefault();reportIssue('unexpected',event.reason instanceof Error?event.reason:new RequestError('Interface error',{kind:'unexpected'}),()=>location.reload())});

let mcpSnapshot;
const splitList=value=>value.split(',').map(s=>s.trim()).filter(Boolean);
async function loadMCP(){mcpSnapshot=await api('/api/mcp?scope='+$('mcp-scope').value);$('mcp-reset').hidden=!mcpSnapshot.overridden;$('mcp-source').textContent=mcpSnapshot.overridden?'Database override · changes apply automatically.':'Inherited from configuration.';$('mcp-bot-hint').textContent='Available bot aliases: '+mcpSnapshot.bots.join(', ');const nodes=mcpSnapshot.servers.map(rowData=>{const d=rowData.definition,row=element('tr'),name=element('div',d.name);name.append(element('small',{http:'Streamable HTTP',sse:'SSE',stdio:'Local process'}[d.transport]||d.transport));cell(row,name);const access=element('div',`Bots: ${(d.bots||[]).join(', ')||'none'}`);access.append(element('small',`Tools: ${(d.tools||[]).join(', ')||'none'}`));cell(row,access);const connection=element('div');connection.append(badge(d.enabled?'Configured':'Disabled',!d.enabled),element('small',mcpChecks.get(mcpSnapshot.scope+'/'+mcpSnapshot.version+'/'+d.name)||'Connection not checked in this session'));cell(row,connection);cell(row,actionMenu('Integration actions',[{label:'Edit server',action:()=>editMCP(rowData)},{label:'Discover tools',action:async()=>{const result=await api('/api/mcp/probe','POST',{scope:mcpSnapshot.scope,name:d.name});mcpChecks.set(mcpSnapshot.scope+'/'+mcpSnapshot.version+'/'+d.name,`Last successful discovery ${new Date().toLocaleTimeString()} · ${(result.tools||[]).length} tools`);$('mcp-discovery-wrap').hidden=false;$('mcp-discovery').textContent=(result.tools||[]).map(t=>`${t.function.name}: ${t.function.description||''}`).join('\n\n')||'No tools advertised.';$('mcp-discovery-wrap').scrollIntoView({block:'nearest'});await loadMCP()}},{label:'Remove server',danger:true,action:async()=>{if(await confirmAsync(`Remove ${d.name}?`,'Its tools will no longer be available to bots.','Remove')){await api('/api/mcp','DELETE',{scope:mcpSnapshot.scope,name:d.name,version:mcpSnapshot.version});notice('Server removed. Applying automatically…');await loadMCP()}}}]));return keyed(row,`mcp/${d.name}`,{rowData,check:mcpChecks.get(mcpSnapshot.scope+'/'+mcpSnapshot.version+'/'+d.name)})});reconcile($('mcp-list'),nodes,'No integrations yet. Add a server when a bot needs external tools.',4);labelTables()}
$('mcp-discovery-close').onclick=()=>{$('mcp-discovery-wrap').hidden=true};
function mcpTransport(){const local=$('mcp-transport').value==='stdio';$('mcp-local').hidden=!local;$('mcp-remote').hidden=local;}
function editMCP(row){const d=row?.definition;$('mcp-form-title').textContent=d?'Edit MCP server':'Add MCP server';$('mcp-name').value=d?.name||'';$('mcp-name').readOnly=!!d;$('mcp-transport').value=d?.transport||'http';$('mcp-url').value=d?.url||'';$('mcp-command').value=d?.command||'';$('mcp-args').value=JSON.stringify(d?.args||[]);$('mcp-token').value='';$('mcp-clear-token').checked=false;$('mcp-env').value='';$('mcp-bots').value=(d?.bots||[]).join(', ');$('mcp-tools').value=(d?.tools||[]).join(', ');$('mcp-enabled').checked=d?.enabled||false;mcpTransport();sheet('mcp-sheet',true);(d?$('mcp-url'):$('mcp-name')).focus();}
$('new-mcp').onclick=()=>editMCP(null);$('mcp-cancel').onclick=()=>sheet('mcp-sheet',false);$('mcp-transport').onchange=mcpTransport;
$('mcp-form').onsubmit=act(async()=>{const local=$('mcp-transport').value==='stdio';const token=local?'':$('mcp-token').value;const env=$('mcp-env').value.trim();await api('/api/mcp','POST',{scope:mcpSnapshot.scope,version:mcpSnapshot.version,replace_token:local||!!token||$('mcp-clear-token').checked,replace_env:!local||!!env,definition:{name:$('mcp-name').value,enabled:$('mcp-enabled').checked,transport:$('mcp-transport').value,url:local?'':$('mcp-url').value,command:local?$('mcp-command').value:'',args:local?JSON.parse($('mcp-args').value||'[]'):[],token,env:local?JSON.parse(env||'{}'):{},bots:splitList($('mcp-bots').value),tools:splitList($('mcp-tools').value)}});sheet('mcp-sheet',false);notice('MCP server saved. Applying automatically…');await loadMCP();});

$('mcp-reset').onclick=act(async()=>{if(await confirmAsync('Remove the MCP database override?','Configuration-file servers apply again on all replicas.','Reset')){await api('/api/settings','DELETE',{scope:mcpSnapshot.scope,name:'mcp.servers',version:mcpSnapshot.version});notice('MCP override removed. Applying configuration-file servers…');await loadMCP();}});

let appliedSettingsAt='';
async function runtimeStatus(){
 const state=await api('/api/runtime');
 const el=$('runtime-status');
 el.textContent=state.state==='error'?'Settings not applied: '+state.error:state.state==='applying'?'Applying settings…':'Settings applied · live updates';
 el.title=el.textContent;
 el.className=state.state==='error'?'error':state.state==='applying'?'applying':'';
 if(state.state==='applied'&&state.applied_at!==appliedSettingsAt&&!document.querySelector('#settings input:focus')){
  appliedSettingsAt=state.applied_at;
  if($('notice').textContent.includes('Applying'))notice('Settings applied.');
  if(!$('settings').hidden)await loadSettings();
 }
}
async function pollRuntime(){let delay=1000;if(document.visibilityState==='visible'){try{await runtimeStatus();clearIssue('runtime')}catch(error){reportIssue('runtime',error,()=>background('runtime',runtimeStatus));delay=10000}}setTimeout(pollRuntime,delay)}
void pollRuntime();

// Cursor navigation is independent for each list. Refresh preserves the selected page.
const listPages={};
async function fetchList(kind,move){
 const page=listPages[kind]||(listPages[kind]={cursor:'',stack:[],next:''});
 if(move==='next'&&page.next){page.stack.push(page.cursor);page.cursor=page.next}
 if(move==='previous'&&page.stack.length)page.cursor=page.stack.pop();
 if(move==='first'){page.cursor='';page.stack=[]}
 const q=new URLSearchParams({limit:50,cursor:page.cursor});appendListFilters(kind,q);if(kind==='jobs'){q.set('job_kind',$('jobs-kind').value);q.set('status',$('jobs-status').value);}
 const cursor=page.cursor,request=(page.request||0)+1;page.request=request;const data=await api('/api/lists/'+kind+'?'+q);if(listPages[kind]!==page||page.request!==request||page.cursor!==cursor)return data;page.next=data.next_cursor;
 snapshot.data[kind]=data.items||[];
 return data;
}
function pager(kind,target){
 let box=$('pager-'+kind);if(!box){box=element('div',undefined,'pager');box.id='pager-'+kind;}if(box.previousElementSibling!==target)target.after(box);
 const p=listPages[kind],signature=JSON.stringify({next:p.next,depth:p.stack.length});if(box.dataset.uiSignature===signature)return;box.dataset.uiSignature=signature;box.replaceChildren();
 box.hidden=!p.next&&!p.stack.length;
 const prev=button('‹ Previous',async()=>{await fetchList(kind,'previous');renderPaged()});prev.disabled=!p.stack.length;
 const next=button('Next ›',async()=>{await fetchList(kind,'next');renderPaged()});next.disabled=!p.next;
 const first=button('First',async()=>{await fetchList(kind,'first');renderPaged()});first.disabled=!p.stack.length;
 box.append(first,prev,element('span','Page '+(p.stack.length+1)),next);
}
function renderTools(items){
 const nodes=items.map(item=>{const row=element('tr'),chat=(snapshot.data.chats||[]).find(c=>c.agent_id===item.agent_id&&String(c.bot_id)===String(item.bot_id)&&String(c.chat_id)===String(item.chat_id)),scope=element('div',chat?.title||`Chat ${item.chat_id}`);scope.append(element('small',botLabel(item)),button(`Job ${item.job_id}`,()=>openJob(item.job_id),'quiet'));cell(row,scope);let payload=item.request;try{if(typeof payload==='string')payload=JSON.parse(payload)}catch{}const toolName=payload?.function?.name||payload?.name||'Tool call',request=element('div',toolName,'technical-cell');request.append(detailBlock('Request details',item.request));cell(row,request);const result=element('div',item.result?'Response available':'No recorded result','technical-cell');if(item.result)result.append(detailBlock('Result details',item.result));cell(row,result);const actions=element('div',undefined,'actions');actions.append(badge(item.resolution||item.state,(!item.resolution&&item.state!=='completed')));if(!item.resolution&&['started','uncertain'].includes(item.state))actions.append(button('Resolve',()=>resolveOutcome(item,item.step)));cell(row,actions);return keyed(row,`tool/${item.job_id}/${item.step}`,{item,chat:chat?.title})});reconcile($('tool-outcomes'),nodes,'No tool calls recorded.',4)
}
let resolutionItem=null;
function resolveOutcome(item,target){
 resolutionItem={job_id:item.job_id,target,version:item.version};
 $('resolution-title').textContent=`Resolve job ${item.job_id} / ${target}`;
 $('resolution-action').value='dismiss';$('resolution-reason').value='';$('resolution-message').value='';$('resolution-time').value='';$('resolution-result').value='';$('resolution-ack').checked=false;resolutionFields();sheet('resolution-sheet',true);$('resolution-reason').focus();
}
function resolutionFields(){const confirm=$('resolution-action').value==='confirm';const delivery=resolutionItem?.target.startsWith('delivery:');$('resolution-delivery').hidden=!confirm||!delivery;$('resolution-tool').hidden=!confirm||delivery}
$('resolution-action').onchange=resolutionFields;
$('resolution-cancel').onclick=()=>sheet('resolution-sheet',false);
$('resolution-sheet').addEventListener('close',()=>{resolutionItem=null});
$('resolution-form').onsubmit=act(async()=>{
 if(!resolutionItem||!$('resolution-ack').checked)throw Error('Confirm that you checked the external outcome');
 const body={...resolutionItem,action:$('resolution-action').value,reason:$('resolution-reason').value};
 if(body.action==='confirm'&&body.target.startsWith('delivery:')){
  body.message_id=Number($('resolution-message').value);body.sent_at=Date.parse($('resolution-time').value);
  if(!Number.isSafeInteger(body.message_id)||body.message_id<=0||!Number.isFinite(body.sent_at))throw Error('A valid message ID and ISO send time with timezone are required');
 }else if(body.action==='confirm'){body.result=$('resolution-result').value;JSON.parse(body.result)}
 await api('/api/resolve-outcome','POST',body);sheet('resolution-sheet',false);notice('Resolution recorded. The uncertain operation will not be repeated.');await refresh();
});
function renderAudit(){const nodes=(snapshot.data.audit||[]).map(a=>{const row=element('tr'),when=element('div',fmtTime(a.created_at));when.append(element('small',a.subject));cell(row,when);const label=WorkspaceModel.auditLabel(a.operation),op=element('div',label);let request={};try{request=JSON.parse(a.request||'{}')}catch{}const target=request.path||request.name||request.id||request.job_id||request.user_id;if(target)op.append(element('small',`Target: ${target}`));op.append(element('small',a.operation));op.append(badge(a.status<400?'Completed':`Failed · ${a.status}`,a.status>=400));cell(row,op);const details=element('details',undefined,'technical'),content=element('div',undefined,'audit-details');details.dataset.auditId=String(a.id);content.append(detailBlock('Request',a.request),detailBlock('Before',a.before_state),detailBlock('After',a.after_state));details.append(element('summary','Review details'),content);cell(row,details);return keyed(row,`audit/${a.id}`,a)});reconcile($('audit-list'),nodes,'No administrative changes recorded yet.',3)}
function labelTables(){document.querySelectorAll('table').forEach(table=>{const labels=Array.from(table.querySelectorAll('thead th')).map(th=>th.textContent.trim());table.querySelectorAll('tbody tr').forEach(row=>Array.from(row.cells).forEach((td,index)=>td.dataset.label=labels[index]||''))})}
function renderPaged(){render();renderAudit();pager('audit',$('audit-list').closest('.table-scroll'));renderTools(snapshot.data.tools||[]);pager('chats',$('chat-list'));pager('bots',$('demo-bot').closest('.form-group'));pager('tasks',$('task-list').closest('.table-scroll'));pager('users',activeTabName==='profiles'?$('profile-list'):$('user-list').closest('.table-scroll'));pager('deliveries',$('deliveries').closest('.table-scroll'));pager('tools',$('tool-outcomes').closest('.table-scroll'));renderJobs(snapshot.data.jobs||[]);pager('jobs',$('jobs-list').closest('.table-scroll'));labelTables()}

let historyCursor='',historyNext='',historyStack=[];
function renderHistoryPager(){
 let box=$('history-pager');if(!box){box=element('div',undefined,'pager');box.id='history-pager';$('history').after(box)}const signature=JSON.stringify({historyNext,depth:historyStack.length});if(box.dataset.uiSignature===signature)return;box.dataset.uiSignature=signature;box.replaceChildren();
 box.hidden=!historyNext&&!historyStack.length;
 const older=button('‹ Older',async()=>{historyStack.push(historyCursor);historyCursor=historyNext;await loadContext()});older.disabled=!historyNext;
 const newer=button('Newer ›',async()=>{historyCursor=historyStack.pop()||'';await loadContext()});newer.disabled=!historyStack.length;
 box.append(older,newer);
}

async function loadStatus(){
 const data=await api('/api/status'),a=data.activity||{};
 const health=$('status-health'),startedAt=data.runtime?.started_at,rev=data.revision||'',healthSignature=JSON.stringify({database:data.database,generated_at:data.generated_at,startedAt,rev});if(health.dataset.uiSignature!==healthSignature){const detail=`Database ${data.database} · started ${startedAt?fmtTime(startedAt):'—'}${rev?' · '+rev:''}`;health.replaceChildren(element('span',undefined,'status-dot'),element('strong','Application ready'),element('span',detail));health.dataset.uiSignature=healthSignature}
 $('status-last-activity').textContent=a.last_activity_at?fmtTime(a.last_activity_at):'—';
 const metrics=[['Bots',a.bots],['Conversations',a.chats],['People',a.users],['Messages',a.messages],['Remembered facts',a.remembered_facts],['Active tasks',a.active_tasks],['Uncertain sends',a.uncertain_deliveries],['Uncertain tools',a.uncertain_tools]];
 reconcile($('status-metrics'),metrics.map(([label,value])=>{const item=element('div',undefined,'status-metric');item.append(element('strong',String(value??0)),element('span',label));return keyed(item,'metric/'+label,{value})}));
 reconcile($('status-queue'),(a.queue||[]).map(item=>keyed(badge(`${item.status}: ${item.count}`,item.status==='dead'||item.status==='retry'),'queue/'+item.status,item)),'Queue is empty');
 reconcile($('status-capabilities'),(data.capabilities||[]).map(item=>{const row=element('div',undefined,'capability-row');row.append(element('strong',item.name),element('small',item.detail),badge(({ready:'Configured',conditional:'Conditional',off:'Disabled'})[item.state]||item.state,item.state==='off'||item.state==='conditional'));return keyed(row,'capability/'+item.name,item)}),'No capability status available.');
 reconcile($('status-profiles'),(data.runtime?.bot_profiles||[]).map(p=>{const card=element('article',undefined,'bot-profile-card');const head=element('div',undefined,'bot-profile-head');const identity=element('div');identity.append(element('strong',p.name||'Unnamed bot'),element('small',p.username?`@${p.username}`:`Bot ${p.bot_id}`));head.append(identity,badge(p.context_included?'In agent context':'Not in context',!p.context_included));const fields=element('dl',undefined,'bot-profile-fields');for(const [label,value] of [['Name',p.name],['Username',p.username?`@${p.username}`:''],['Bio',p.bio],['Description',p.description],['Avatar analysis',p.avatar_description||(p.avatar_present?'Avatar present; analysis unavailable.':'No avatar.')]])fields.append(element('dt',label),element('dd',value||'Not set'));card.append(head,fields,element('small',`Profile refreshed ${p.refreshed_at?fmtTime(p.refreshed_at):'—'}`,'bot-profile-refresh'));return keyed(card,`bot-profile/${p.agent_id||''}/${p.bot_id}`,p)}),'No active bot profiles.');
 $('status-failures-panel').hidden = !(a.recent_failures || []).length;
 recentFailures=a.recent_failures||[];renderFailureGroups();
}

let selectedSkillName='',selectedSkillVersionID=0;
function skillScope(){const [agent_id,bot]=($('skill-bot').value||'').split('/');return{agent_id,bot_id:Number(bot)}}
async function loadSkills(){

 const sc=skillScope(),list=$('skill-list');if(!sc.agent_id||!sc.bot_id){reconcile(list,[],'No bot is available.');return}
 const data=await api('/api/skills?'+new URLSearchParams(sc));if(JSON.stringify(skillScope())!==JSON.stringify(sc))return;const skills=data.skills||[],nodes=skills.map(skill=>{const item=button('',()=>selectSkill(skill.name),'capability-item');item.dataset.skillName=skill.name;item.classList.toggle('selected',skill.name===selectedSkillName);const head=element('span',undefined,'capability-item-head');head.append(element('strong',skill.name),badge(skill.status,skill.status!=='active'));item.append(head,element('small',skill.description),element('span',`Version ${skill.version} · ${fmtTime(skill.updated_at)}`,'capability-meta'));return keyed(item,'skill/'+skill.name,{skill,selected:skill.name===selectedSkillName})});reconcile(list,nodes,'No skills yet. The agent can create one when it finds a reusable workflow.');
 $('skills-catalog-panel').classList.toggle('empty-catalog',!skills.length);if(!skills.length){selectedSkillName='';selectedSkillVersionID=0;$('skill-source').textContent='The Starlark source will appear here.';return}
 const next=(data.skills||[]).find(s=>s.name===selectedSkillName)||(data.skills||[])[0];await selectSkill(next.name)
}
async function selectSkill(name){
 if(selectedSkillName!==name)selectedSkillVersionID=0;selectedSkillName=name;document.querySelectorAll('#skill-list [data-skill-name]').forEach(b=>b.classList.toggle('selected',b.dataset.skillName===name));const sc=skillScope(),scopeSignature=`${sc.agent_id}/${sc.bot_id}`;const data=await api('/api/skills?'+new URLSearchParams({...sc,name}));if(selectedSkillName!==name||scopeSignature!==`${skillScope().agent_id}/${skillScope().bot_id}`)return;const versions=data.versions||[],latest=versions[0];if(!latest)return;
 const identity=$('skill-identity'),identitySignature=JSON.stringify({name:latest.name,description:latest.description,status:latest.status});if(identity.dataset.uiSignature!==identitySignature){const title=element('div');title.append(element('h2',latest.name),element('p',latest.description));const sc=skillScope();const menuItems=[];if(latest.status==='pending'){menuItems.push({label:'Approve skill',action:async()=>{if(!(await confirmAsync(`Approve skill ${latest.name}?`,'Skill moves to draft; the bot can then test and activate it.','Approve')))return;await api('/api/skills/approve','POST',{...sc,name:latest.name,version:latest.version});notice('Skill approved.');await loadSkills()}});menuItems.push({label:'Reject skill',danger:true,action:async()=>{if(!(await confirmAsync(`Reject skill ${latest.name}?`,'This version will be permanently removed.','Reject')))return;await api('/api/skills/reject','POST',{...sc,name:latest.name,version:latest.version});notice('Skill rejected.');selectedSkillName='';await loadSkills()}})}menuItems.push({label:'Delete skill',danger:true,action:async()=>{if(!(await confirmAsync('Delete this skill?','All versions will be permanently removed.','Delete')))return;await api('/api/skills','DELETE',{...sc,name:latest.name});notice('Skill deleted.');selectedSkillName='';await loadSkills()}});const del=actionMenu('Actions',menuItems);identity.replaceChildren(title,badge(latest.status,latest.status!=='active'),del);identity.dataset.uiSignature=identitySignature}
 const nodes=versions.map(version=>{const chip=button(`v${version.version}`,()=>showSkillVersion(version),'version-chip'+(version.id===selectedSkillVersionID?' selected':''));chip.title=`${version.status} · ${fmtTime(version.updated_at)}`;return keyed(chip,'skill-version/'+version.id,version)});reconcile($('skill-versions'),nodes);showSkillVersion(versions.find(version=>version.id===selectedSkillVersionID)||latest)
}
function showSkillVersion(version){selectedSkillVersionID=version.id;document.querySelectorAll('#skill-versions button').forEach(b=>b.classList.toggle('selected',b.dataset.uiKey===`skill-version/${version.id}`));setText($('skill-source'),version.source);setText($('skill-test-output'),version.error||version.test_output||'No test result.')}

function currentVFSScope(){return(snapshot.data.chats||[]).find(c=>scopeKey(c)===$('vfs-scope').value)}
let selectedVFSPath='',selectedVFSScope='';
const fileCache=new Map(),fileExpanded=new Set();
function fileScopeKey(scope){return chatBehaviorKey(scope)}
function renderVFSFile(path,file){
 const sc=currentVFSScope();if(!sc)return;
 $('vfs-preview').hidden=false;$('vfs-empty').hidden=true;
 const identity=$('vfs-identity'),signature=JSON.stringify({scope:scopeKey(sc),path,version:file.version});
 if(identity.dataset.uiSignature!==signature){const title=element('div');title.append(element('h2',path),element('p',`${botLabel(sc)} · ${sc.title||sc.chat_id}`),element('small',`${file.mime_type} · ${new TextEncoder().encode(file.content||'').length.toLocaleString()} bytes · v${file.version} · ${fmtTime(file.updated_at)}`));
 const del=actionMenu('File actions',[{label:'Delete file',danger:true,action:async()=>{if(!(await confirmAsync('Delete this file?',`${path} will be permanently deleted.`,'Delete')))return;await api('/api/vfs','DELETE',{...Object.fromEntries(new URLSearchParams(params(sc))),path});notice('File deleted.');clearVFSFile();await loadVFS()}}]);identity.replaceChildren(title,del);identity.dataset.uiSignature=signature}
 setText($('vfs-content'),file.content||'');
}
function clearVFSFile(){selectedVFSPath='';$('vfs-preview').hidden=true;$('vfs-empty').hidden=false;$('skills-files-panel').classList.remove('file-open');setText($('vfs-content'),'')}
function renderFileTree(){
 const list=$('vfs-list'),nodes=[],groups=new Map(),current=currentVFSScope(),query=$('vfs-search').value;
 for(const scope of snapshot?.data.chats||[]){const key=`${scope.agent_id}/${scope.bot_id}`;if(!groups.has(key))groups.set(key,[]);if(!groups.get(key).some(c=>fileScopeKey(c)===fileScopeKey(scope)))groups.get(key).push(scope)}
 function entry(key,label,depth,expanded,action,selected=false){const row=button(label,action,'file-tree-row'+(selected?' selected':''));row.style.paddingInlineStart=`${12+depth*18}px`;if(expanded!==null)row.setAttribute('aria-expanded',String(expanded));if(selected)row.setAttribute('aria-current','true');nodes.push(keyed(row,key,{label,depth,expanded,selected}));}
 function toggle(key){if(fileExpanded.has(key))fileExpanded.delete(key);else fileExpanded.add(key);renderFileTree()}
 for(const [botKey,scopes]of groups){const root='bot/'+botKey;entry(root,`${fileExpanded.has(root)?'▾':'▸'} ${botLabel(scopes[0])}/`,0,fileExpanded.has(root),()=>toggle(root));if(!fileExpanded.has(root))continue;
 for(const sc of scopes){const key=fileScopeKey(sc),folder='chat/'+key,cache=fileCache.get(key),active=current&&fileScopeKey(current)===key;
 entry(folder,`${fileExpanded.has(folder)?'▾':'▸'} ${sc.title||'Chat '+sc.chat_id}/${cache?' ('+cache.length+')':''}`,1,fileExpanded.has(folder),async()=>{if(currentVFSScope()&&fileScopeKey(currentVFSScope())===key&&fileExpanded.has(folder)){fileExpanded.delete(folder);renderFileTree();return}$('vfs-scope').value=scopeKey(sc);selected=sc;fileExpanded.add(folder);$('vfs-search').value='';await loadVFS()},active&&!selectedVFSPath);
 if(!fileExpanded.has(folder)||!cache)continue;
 const files=active?FileTreeModel.matching(cache,query):cache,tree=FileTreeModel.tree(files);
 function visit(parent,depth){for(const node of parent.children){const path='/'+node.path,nodeKey=key+'/'+node.path+(node.directory?'/':'');
 if(node.directory){const expanded=(active&&!!query)||fileExpanded.has(nodeKey);entry(nodeKey,`${expanded?'▾':'▸'} ${node.name}/`,depth,expanded,()=>toggle(nodeKey));if(expanded)visit(node,depth+1)}
 else entry(nodeKey,node.name,depth,null,()=>selectTreeFile(sc,path),active&&selectedVFSPath===path);
 }}visit(tree,2);
 if(!files.length){const empty=element('p',cache.length?'No matching files.':'Empty folder.','file-tree-empty');nodes.push(keyed(empty,folder+'/empty',{query,count:cache.length}))}
 }}
 reconcile(list,nodes,'No bot conversations are available.');
 const files=current?fileCache.get(fileScopeKey(current)):null;
 setText($('vfs-count'),files?`${files.length}${files.length===500?'+':''} file${files.length===1?'':'s'} in ${current.title||'selected chat'}${files.length===500?' · first 500 shown':''}`:'Choose a chat folder to load its files.');
 if(!selectedVFSPath)setText($('vfs-empty'),files?.length?'Choose a file from the tree to read its contents.':files?'This chat folder is empty. Files created by the bot will appear here.':'Open a chat folder to browse its files.');
}
async function selectTreeFile(sc,path){
 $('vfs-scope').value=scopeKey(sc);selected=sc;selectedVFSScope=scopeKey(sc);selectedVFSPath=path;$('vfs-search').value='';
 $('skills-files-panel').classList.add('file-open');
 const cached=fileCache.get(fileScopeKey(sc))?.find(file=>'/'+file.path===path);if(cached)renderVFSFile(path,cached);renderFileTree();
 const query=new URLSearchParams(params(sc));query.set('path',path);
 const data=await api('/api/vfs?'+query);
 if(currentVFSScope()&&scopeKey(currentVFSScope())===scopeKey(sc)&&selectedVFSPath===path)renderVFSFile(path,data.file);
}
async function loadVFS(){
 const sc=currentVFSScope();if(!sc){renderFileTree();clearVFSFile();return}
 const scopeSignature=scopeKey(sc),key=fileScopeKey(sc);if(selectedVFSScope!==scopeSignature){selectedVFSScope=scopeSignature;clearVFSFile();fileExpanded.add('bot/'+sc.agent_id+'/'+sc.bot_id);fileExpanded.add('chat/'+key)}
 const data=await api('/api/vfs?'+params(sc));if(!currentVFSScope()||scopeKey(currentVFSScope())!==scopeSignature)return;
 const files=data.files||[];fileCache.set(key,files);const chosen=files.find(file=>'/'+file.path===selectedVFSPath);
 if(chosen)renderVFSFile(selectedVFSPath,chosen);else clearVFSFile();renderFileTree();
}
$('vfs-search').oninput=renderFileTree;
$('vfs-back').onclick=()=>{$('skills-files-panel').classList.remove('file-open');$('vfs-search').focus()};
$('skill-bot').onchange=act(loadSkills);$('vfs-scope').onchange=act(loadVFS);


$('settings-scope').onchange=act(loadSettings);

$('mcp-scope').onchange=act(async()=>{sheet('mcp-sheet',false);await loadMCP()});
$('jobs-kind').onchange=act(changeJobFilters);
$('jobs-status').onchange=act(changeJobFilters);

function jobScopeLabel(job){const chat=(snapshot?.data.chats||[]).find(c=>chatBehaviorKey(c)===chatBehaviorKey(job));return `${job.chat_title||chat?.title||'Chat '+job.chat_id} · ${botLabel(job)}${job.thread_id?' · Topic '+job.thread_id:''}`}
async function changeJobFilters(){listPages.jobs={cursor:'',stack:[],next:''};await loadJobs()}
let inspectedJob=0;
async function openJob(id){
 inspectedJob=Number(id);$('job-title').textContent=`Job ${id}`;$('job-detail').replaceChildren(element('p','Loading job…'));sheet('job-sheet',true);
 try{
 const data=await api('/api/jobs/'+encodeURIComponent(id));if(inspectedJob!==Number(id)||!$('job-sheet').open)return;
 const job=data.job,box=$('job-detail'),parts=[];
 const overview=element('section');overview.append(element('h3',jobKindLabels[job.kind]||job.kind),element('p',jobScopeLabel(job)),badge(job.status,job.status==='dead'),element('p',`Created ${fmtTime(job.created_at)} · Updated ${fmtTime(job.updated_at)}`));parts.push(overview);
 const outcome=element('section');outcome.append(element('h3','Execution'),element('p',`${job.attempts} of ${job.max_attempts} attempts used.`));
 if(job.failure_class)outcome.append(element('p',`${job.status==='completed'?'Previous failure: ':''}${failureLabel(job)}${job.phase?' · '+job.phase:''}`));
 if(job.status==='dead')outcome.append(element('p',Number(job.attempts)<Number(job.max_attempts)?'Stopped before the retry limit. No automatic retry is scheduled.':'Retry limit reached. No automatic retry is scheduled.'));
 outcome.append(element('p','The database stores the latest state and attempt count, not a per-attempt log or raw model response.','section-lead'));parts.push(outcome);
 const request=element('section');request.append(element('h3','Original request'));
 let payload={};try{payload=JSON.parse(job.payload||'{}')}catch{}
 if(data.source.length)for(const m of data.source)request.append(element('small',`Message ${m.message_id} · ${fmtTime(m.sent_at)}`),element('p',m.text,'job-copy'));
 else request.append(element('p',payload.prompt||'No source message is available for this job.','job-copy'));
 request.append(detailBlock('Technical payload',job.payload));parts.push(request);
 const tools=element('section');tools.append(element('h3',`Tool calls (${data.tools.length})`));
 if(!data.tools.length)tools.append(element('p','No persisted tool calls.'));
 for(const tool of data.tools){const row=element('article');let req={};try{req=JSON.parse(tool.request)}catch{}row.append(element('strong',req.name||req.function?.name||tool.step),badge(tool.resolution||tool.state,tool.state==='uncertain'&&!tool.resolution),detailBlock('Request',tool.request),detailBlock('Result',tool.result));tools.append(row)}parts.push(tools);
 const deliveries=element('section');deliveries.append(element('h3','Delivery'));
 if(!data.deliveries.length)deliveries.append(element('p','No persisted outgoing delivery.'));
 for(const delivery of data.deliveries){const row=element('article');row.append(element('strong',delivery.kind==='failure_notice'?'Failure notification':'Response'),badge(deliveryState(delivery),delivery.state!=='sent'),element('p',delivery.text,'job-copy'),element('small',`Job ${delivery.job_id}${delivery.message_id?' · Telegram message '+delivery.message_id:''}`));deliveries.append(row)}parts.push(deliveries);
 const chat=(snapshot?.data.chats||[]).find(c=>scopeKey(c)===scopeKey(job));if(chat)parts.push(button('Open conversation',async()=>{sheet('job-sheet',false);tab('conversations');await selectConversation(chat)},'quiet'));
 if(job.status==='dead')parts.push(button('Replay unfinished work',async()=>{if(await confirmAsync(`Replay job ${id}?`,'Completed steps are reused. Unfinished work may call tools or send a message; inspect the results above before replaying.','Replay')){await api('/api/queue-replay','POST',{job_id:Number(id)});await openJob(id)}},'quiet'));
 box.replaceChildren(...parts);
 }catch(error){if(inspectedJob===Number(id))$('job-detail').replaceChildren(element('p','Could not load this job.'),button('Try again',()=>openJob(id)));throw error}
}

const mcpChecks=new Map();
let botLimitDefaults=null,chatLimitDefaults=null,recentFailures=[],showOlderFailures=false;
function renderEffectiveLimits(){
 if(botLimitDefaults){const d=botLimitDefaults;setText($('bot-effective-limits'),`Effective per reply: ${WorkspaceModel.effectiveLimit(d.global_tool_rounds,$('bot-tool-rounds').value)} rounds, ${WorkspaceModel.effectiveLimit(d.global_tool_calls,$('bot-tool-calls').value)} calls. Worker global limits: ${d.global_tool_rounds} / ${d.global_tool_calls}. Positive bot caps can only lower these limits. Unsaved edits are a preview.`)}
 if(chatLimitDefaults){const d=chatLimitDefaults;setText($('chat-effective-limits'),`Effective here: ${WorkspaceModel.effectiveLimit(d.global_tool_rounds,d.tool_rounds,$('chat-tool-rounds').value)} rounds, ${WorkspaceModel.effectiveLimit(d.global_tool_calls,d.tool_calls,$('chat-tool-calls').value)} calls. Global: ${d.global_tool_rounds} / ${d.global_tool_calls}; bot cap: ${d.tool_rounds||'inherited'} / ${d.tool_calls||'inherited'}. Unsaved edits are a preview.`)}
}
for(const id of ['bot-tool-rounds','bot-tool-calls','chat-tool-rounds','chat-tool-calls'])$(id).oninput=renderEffectiveLimits;
function syncWorkspaceContext(name){
 if(!selected)return;
 const controls={knowledge:['memory-scope',scopeKey(selected)],files:['vfs-scope',scopeKey(selected)],instructions:['bot-prompt-scope',`${selected.agent_id}/${selected.bot_id}`],'tool-limits':['limits-bot',`${selected.agent_id}/${selected.bot_id}`],skills:['skill-bot',`${selected.agent_id}/${selected.bot_id}`],behaviour:['behaviour-chat-filter',chatBehaviorKey(selected)],tasks:['tasks-context',scopeKey(selected)]};
 const control=controls[name];if(control&&$(control[0]))$(control[0]).value=control[1];
}
function renderFailureGroups(){
 const groups=WorkspaceModel.failureGroups(recentFailures),shown=showOlderFailures?groups:groups.filter(g=>Date.now()-Number(g.latest.updated_at)<86400000).slice(0,3);
 reconcile($('status-failures'),shown.map(group=>{const item=group.latest,row=element('div',undefined,'failure-row');row.append(button(`${failureLabel(item)} · ${group.items.length} failure${group.items.length===1?'':'s'}`,()=>openJob(item.id),'quiet job-link'),element('time',fmtTime(item.updated_at)),element('small',`${jobKindLabels[item.kind]||item.kind} · ${jobScopeLabel(item)}`));if(group.items.length>1){const details=element('details');details.append(element('summary','Other failures in this group'));for(const job of group.items)details.append(button(`Job ${job.id} · ${fmtTime(job.updated_at)}`,()=>openJob(job.id),'quiet'));row.append(details)}return keyed(row,'failure-group/'+item.id,group)}),'No failed jobs in the last 24 hours among the ten most recent failures.');
 $('failures-toggle').hidden=groups.length===shown.length&&!showOlderFailures;setText($('failures-toggle'),showOlderFailures?'Show recent failures':'Show all recent failure groups');
}
$('failures-toggle').onclick=()=>{showOlderFailures=!showOlderFailures;renderFailureGroups()};
let sourceRequest=0;
async function openSource(scope,messageID){const request=++sourceRequest;sheet('source-sheet',true);$('source-detail').replaceChildren(element('p','Loading source…'));try{const q=new URLSearchParams(params(scope));q.set('message_id',messageID);const m=await api('/api/source-message?'+q);if(request!==sourceRequest||!$('source-sheet').open)return;$('source-detail').replaceChildren(element('small',`Message ${m.message_id} · ${fmtTime(m.sent_at)}`),element('p',m.text,'job-copy'))}catch{if(request!==sourceRequest)return;$('source-detail').replaceChildren(element('p','The original message is no longer available in this context.'))}}
function contextSourceText(items){return (items||[]).map(item=>[item.date||item.kind,item.text||item.content].filter(Boolean).join(' · ')).join('\n\n')||'No saved sources.'}
$('context-preview').onclick=act(async()=>{
 const bot=$('bot-prompt-scope').value,chat=selected&&`${selected.agent_id}/${selected.bot_id}`===bot?selected:null;
 sheet('context-sheet',true);const box=$('context-detail');box.replaceChildren(element('p',chat?'Loading context sources…':'Select a conversation for this bot first.'));
 if(!chat){box.append(button('Choose conversation',()=>{sheet('context-sheet',false);tab('conversations')},'quiet'));return}
 const data=await api('/api/context-sources?'+params(chat));box.replaceChildren(element('h3',jobScopeLabel(chat)),element('p','Saved sources, not an exact replay of a model request. The worker adds current identity, time, sender profile and selected history, within its context budget.','section-lead'),detailBlock('Base instruction',$('effective-prompt').textContent),detailBlock('Shared knowledge',data.knowledge),detailBlock('Approved corrections',contextSourceText(data.corrections)),detailBlock('Conversation memory',contextSourceText(data.memory)),detailBlock('Remembered facts',contextSourceText(data.facts)));
 box.append(button('View bot identity',()=>{sheet('context-sheet',false);tab('bot-profiles')},'quiet'));
});

const listFilterState={users:{q:'',actor_type:''},deliveries:{q:'',status:''},tools:{q:'',status:''},audit:{q:'',status:''}};
const filterInputs=new Map(),filterTimers=new Map();
function appendListFilters(kind,query){
 for(const [key,value]of Object.entries(listFilterState[kind]||{}))if(value)query.set(key,value);
 if(kind==='tasks'){const scope=(snapshot?.data.chats||[]).find(c=>scopeKey(c)===$('tasks-context')?.value);if(scope)for(const [key,value]of params(scope))query.set(key,value)}
}
function addListFilters(kind,host,options){
 const bar=element('div',undefined,'controls list-filters'),label=element('label','Search'),input=element('input');input.type='search';input.placeholder=options.placeholder;label.append(input);bar.append(label);
 const field=kind==='users'?'actor_type':'status',filter=select(options.options,'').select,filterLabel=element('label',kind==='users'?'People / bots':'Status');filterLabel.append(filter);bar.append(filterLabel);
 const key=kind+'-controls',controls=filterInputs.get(key)||[];controls.push({input,filter});filterInputs.set(key,controls);
 const update=()=>{listFilterState[kind]={q:input.value,[field]:filter.value};for(const other of controls){other.input.value=input.value;other.filter.value=filter.value}clearTimeout(filterTimers.get(kind));filterTimers.set(kind,setTimeout(()=>act(async()=>{listPages[kind]={cursor:'',stack:[],next:''};await fetchList(kind);renderPaged()})(),180))};
 input.oninput=update;filter.onchange=update;bar.append(button('Clear',()=>{input.value='';filter.value='';update()},'quiet'));host.after(bar);
}
const peopleOptions={placeholder:'Name, username or user ID',options:[['','Everyone'],['human','People'],['bot','Bots']]};
addListFilters('users',$('people-access-panel').querySelector('.section-lead'),peopleOptions);
addListFilters('users',$('profiles').querySelector('.section-head'),peopleOptions);
addListFilters('deliveries',$('outgoing').querySelector('.section-lead'),{placeholder:'Message, chat ID or job ID',options:[['','All statuses'],['sent','Sent'],['sending','Sending'],['uncertain','Needs review']]});
addListFilters('tools',$('outcomes').querySelector('.section-lead'),{placeholder:'Tool, request or job ID',options:[['','All statuses'],['completed','Completed'],['started','Started'],['uncertain','Needs review']]});
addListFilters('audit',$('audit').querySelector('.section-lead'),{placeholder:'Action, actor or changed object',options:[['','All results'],['completed','Successful'],['failed','Rejected / failed']]});
const taskContext=element('select');taskContext.id='tasks-context';const taskContextLabel=element('label','Conversation');taskContextLabel.append(taskContext);$('tasks').querySelector('.controls').prepend(taskContextLabel);
taskContext.onchange=act(async()=>{await fetchList('tasks','first');renderTasks(snapshot.data.tasks||[]);pager('tasks',$('task-list').closest('.table-scroll'))});
let memoryView=null;
function renderMemoryView(){if(!memoryView)return;const {scope,data,legacy}=memoryView;renderMemoryLines(scope,data.Memory||[],legacy);renderMemoryFacts(scope,data.ExplicitMemories||[]);setText($('memory-filter-note'),$('memory-since').value?'Date filter applies to dated events; undated notes and directives are hidden.':'Search covers loaded conversation memory and saved facts.');}
for(const id of ['memory-search','memory-kind','memory-since'])$(id).oninput=renderMemoryView;
$('memory-clear').onclick=()=>{for(const id of ['memory-search','memory-kind','memory-since'])$(id).value='';renderMemoryView()};

$('behaviour-search').oninput=renderBehaviour;
function selectWorkspaceBot(value){
 const candidates=(snapshot?.data.chats||[]).filter(c=>`${c.agent_id}/${c.bot_id}`===value);
 selected=candidates.find(c=>selected&&c.chat_id===selected.chat_id&&(c.thread_id||0)===(selected.thread_id||0))||candidates[0]||null;
 for(const id of ['bot-prompt-scope','limits-bot','skill-bot'])$(id).value=value;
}
for(const [id,load]of [['bot-prompt-scope',loadBotPrompt],['limits-bot',loadBotLimits],['skill-bot',loadSkills]])$(id).onchange=act(async()=>{selectWorkspaceBot($(id).value);await load()});

function correctionContent(c){
 const content=element('div',c.text),similar=WorkspaceModel.similarCorrections(c,behaviourData);
 if(similar.length){
  const details=element('details',undefined,'similar-corrections');details.append(element('summary',`Similar wording: ${similar.length} rule${similar.length===1?'':'s'}`),element('small','Compare the meaning, including negation. These suggestions do not merge or change rules.'));
  for(const {rule} of similar){const item=element('article');item.append(element('strong',`#${rule.id} · ${rule.status}`),element('p',rule.text));if(rule.reason)item.append(element('small',rule.reason));if(rule.source_message_id)item.append(button('Source message',()=>openSource({...rule,thread_id:rule.source_thread_id||0},rule.source_message_id),'quiet'));details.append(item)}
  content.append(details);
 }
 return content;
}
