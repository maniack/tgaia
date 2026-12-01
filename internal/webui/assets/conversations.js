/* Conversation identity excludes the bot; history scope deliberately includes it. */
const ConversationModel = (() => {
 const key = scope => JSON.stringify([scope.agent_id, String(scope.chat_id), String(scope.thread_id || 0)]);
 function group(scopes) {
  const groups = new Map();
  for (const scope of scopes) {
   const id = key(scope);
   if (!groups.has(id)) groups.set(id, {key: id, scopes: []});
   const entry = groups.get(id);
   if (!entry.scopes.some(s => String(s.bot_id) === String(scope.bot_id))) entry.scopes.push(scope);
  }
  return [...groups.values()];
 }
 function choose(scopes, botID) {
  return scopes.find(s => String(s.bot_id) === String(botID)) || scopes[0];
 }
 function label(bot) {
  const name = bot.bot_name || bot.name, username = (bot.bot_username || bot.username || '').replace(/^@/, '');
  return name && username ? `${name} · @${username}` : name || (username ? '@' + username : `Bot ${bot.bot_id}`);
 }
 return {key, group, choose, label};
})();
if (typeof module !== 'undefined') module.exports = ConversationModel;
