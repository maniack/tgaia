const {test}=require('node:test');const assert=require('node:assert/strict');const model=require('../assets/workspace.js');
test('effective limits inherit zero caps and only accept stricter positive caps',()=>{
 assert.equal(model.effectiveLimit(12,0,0),12);assert.equal(model.effectiveLimit(12,8,4),4);assert.equal(model.effectiveLimit(12,20,0),12);assert.equal(model.effectiveLimit(12,4,8),4);
});
test('audit labels describe the object while unknown operations remain readable',()=>{
 assert.equal(model.auditLabel('DELETE /api/tasks'),'Removed scheduled task');assert.equal(model.auditLabel('PATCH /api/memory/line'),'Edited memory entry');assert.equal(model.auditLabel('POST /api/unrecognized'),'POST /api/unrecognized');
});
test('failure groups never merge different bot scopes and choose the latest occurrence',()=>{
 const a={agent_id:'a',bot_id:1,chat_id:2,kind:'respond',failure_class:'llm_invalid',updated_at:5};const b={...a,updated_at:8};const groups=model.failureGroups([a,b,{...a,bot_id:3}]);assert.equal(groups.length,2);assert.equal(groups[0].latest,b);assert.equal(groups[0].items.length,2);
});
test('memory filters combine case-insensitive search, type and event dates',()=>{
 const note={content:'Remember Alice',kind:'note'};assert.equal(model.matchesMemory(note,'ALICE','note',''),true);assert.equal(model.matchesMemory(note,'','event',''),false);assert.equal(model.matchesMemory(note,'','','2026-01-01'),false);assert.equal(model.matchesMemory({...note,kind:'event',date:'2026-02-01'},'Alice','event','2026-01-01'),true);
});
test('similar corrections compare wording within one bot/chat, including disabled rules',()=>{
 const rule={id:1,agent_id:'a',bot_id:2,chat_id:3,text:'Отвечай кратко и только на русском языке'};
 const near={...rule,id:2,text:'Отвечай только на русском языке и кратко',status:'disabled'};
 const other={...near,id:3,bot_id:4};
 assert.deepEqual(model.similarCorrections(rule,[rule,near,other,{...rule,id:4,text:'Используй инструмент поиска для прогноза погоды'}]).map(x=>x.rule.id),[2]);
 assert.equal(model.correctionSimilarity('',''),0);
 assert.equal(model.correctionSimilarity('Ёлка!','елка'),1);
 assert.ok(model.correctionSimilarity('Отвечай только на русском языке','Не отвечай только на русском языке')>.58,'negation remains a comparison candidate, never an automatic merge');
});
