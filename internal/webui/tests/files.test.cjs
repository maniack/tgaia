const {test}=require('node:test');
const assert=require('node:assert/strict');
const model=require('../assets/files.js');
test('folders are inferred from paths and sorted before files',()=>{
 const files=[{path:'z.txt'},{path:'notes/2026/report.md'},{path:'notes/a.txt'},{path:'a.txt'}];
 const tree=model.tree(files);
 assert.deepEqual(tree.children.map(n=>n.name),['notes','a.txt','z.txt']);
 assert.equal(tree.children[0].children[0].path,'notes/2026');
 assert.equal(tree.children[0].children[0].children[0].file,files[1]);
});
test('search matches full paths without changing the source collection',()=>{
 const files=[{path:'Reports/May.txt'},{path:'notes/a.txt'}];
 assert.deepEqual(model.matching(files,'REPORTS/'),[files[0]]);
 assert.equal(files.length,2);
 assert.deepEqual(model.tree([]).children,[]);
});
test('a file and a folder with the same basename remain distinct',()=>{
 const tree=model.tree([{path:'report'},{path:'report/a.txt'}]);
 assert.equal(tree.children.length,2);
 assert.equal(tree.children[0].directory,true);
 assert.equal(tree.children[1].directory,false);
});
