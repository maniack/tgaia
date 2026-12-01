const {test} = require('node:test');
const assert = require('node:assert/strict');
const model = require('../assets/conversations.js');
const scope = (bot_id, chat_id = 100, thread_id = 0, agent_id = 'test') => ({agent_id, bot_id, chat_id, thread_id, title: 'Same title'});

test('one conversation contains both bot scopes without merging their histories', () => {
 const a = scope(1), b = scope(2);
 const groups = model.group([a, scope(3, 200), b]);
 assert.equal(groups.length, 2);
 assert.deepEqual(groups[0].scopes, [a, b]);
 assert.equal(model.choose(groups[0].scopes, '2'), b);
 assert.equal(model.choose(groups[0].scopes, 'removed-bot'), a);
});
test('same titles do not merge different chats, agents or forum topics', () => {
 assert.equal(model.group([scope(1), scope(2), scope(1, 200), scope(1, 100, 5), scope(1, 100, 0, 'other')]).length, 4);
 assert.equal(model.key(scope(1)), model.key(scope(2)));
});
test('duplicate scope rows do not inflate bot count', () => {
 assert.equal(model.group([scope(1), scope('1'), scope(2)])[0].scopes.length, 2);
});
test('bot names retain usernames for distinction and fall back safely', () => {
 assert.equal(model.label({bot_name:'Helper', bot_username:'helper_bot'}), 'Helper · @helper_bot');
 assert.equal(model.label({bot_username:'@helper_bot'}), '@helper_bot');
 assert.equal(model.label({bot_name:'Helper'}), 'Helper');
 assert.equal(model.label({bot_id:42}), 'Bot 42');
});
