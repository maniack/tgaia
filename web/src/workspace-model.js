"use strict";
const WorkspaceModel = (() => {
  function effectiveLimit(global, ...caps) {
    return caps.reduce(
      (value, cap) =>
        Number(cap) > 0 && Number(cap) < value ? Number(cap) : value,
      Number(global),
    );
  }
  function auditLabel(operation) {
    const [method, path] = String(operation || "").split(" ");
    const nouns = {
      "/api/tasks": "scheduled task",
      "/api/memory/line": "memory entry",
      "/api/memory": "remembered fact",
      "/api/knowledge": "shared knowledge",
      "/api/prompt": "bot instructions",
      "/api/bot-tool-limits": "bot tool limits",
      "/api/chat-behavior": "reply rules",
      "/api/user-role": "user role",
      "/api/user-block": "user block",
      "/api/chat-block": "conversation block",
      "/api/settings": "runtime setting",
      "/api/corrections": "behaviour correction",
      "/api/mcp": "integration",
      "/api/vfs": "file",
      "/api/skills": "skill",
      "/api/queue-replay": "job replay",
      "/api/queue-cancel": "job cancellation",
      "/api/resolve-outcome": "outcome resolution",
    };
    const noun = nouns[path];
    return noun
      ? `${method === "DELETE" ? "Removed" : method === "PATCH" ? "Edited" : "Updated"} ${noun}`
      : String(operation || "Administrative change").replaceAll("_", " ");
  }
  function failureGroups(items) {
    const groups = new Map();
    for (const item of items) {
      const key = [
        item.agent_id,
        item.bot_id,
        item.chat_id,
        item.kind,
        item.failure_class,
      ].join("/");
      if (!groups.has(key)) groups.set(key, { latest: item, items: [] });
      const group = groups.get(key);
      group.items.push(item);
      if (Number(item.updated_at) > Number(group.latest.updated_at))
        group.latest = item;
    }
    return [...groups.values()].sort(
      (a, b) => Number(b.latest.updated_at) - Number(a.latest.updated_at),
    );
  }
  function matchesMemory(item, query, kind, date) {
    return (
      (!query ||
        String(item.content || "")
          .toLocaleLowerCase()
          .includes(query.trim().toLocaleLowerCase())) &&
      (!kind || item.kind === kind) &&
      (!date || String(item.date || "") >= date)
    );
  }
  // Wording similarity is a review aid, never proof that two rules mean the same thing.
  function correctionSimilarity(left, right) {
    const normalize = (text) =>
      String(text || "")
        .normalize("NFKC")
        .toLocaleLowerCase()
        .replace(/ё/g, "е")
        .replace(/[^\p{L}\p{N}]+/gu, " ")
        .trim();
    const a = normalize(left),
      b = normalize(right);
    if (!a || !b) return 0;
    if (a === b) return 1;
    const grams = (text) => {
      const out = new Set();
      for (const word of text.split(" ")) {
        if (word.length < 3) continue;
        for (let i = 0; i < word.length - 2; i++) out.add(word.slice(i, i + 3));
      }
      return out;
    };
    const x = grams(a),
      y = grams(b);
    if (!x.size || !y.size) return 0;
    let overlap = 0;
    for (const gram of x) if (y.has(gram)) overlap++;
    return (2 * overlap) / (x.size + y.size);
  }
  function similarCorrections(rule, items) {
    return items
      .filter(
        (item) =>
          item.id !== rule.id &&
          item.agent_id === rule.agent_id &&
          String(item.bot_id) === String(rule.bot_id) &&
          String(item.chat_id) === String(rule.chat_id),
      )
      .map((item) => ({
        rule: item,
        score: correctionSimilarity(rule.text, item.text),
      }))
      .filter((item) => item.score >= 0.58)
      .sort(
        (a, b) => b.score - a.score || Number(b.rule.id) - Number(a.rule.id),
      )
      .slice(0, 3);
  }
  return {
    effectiveLimit,
    auditLabel,
    failureGroups,
    matchesMemory,
    correctionSimilarity,
    similarCorrections,
  };
})();

export default WorkspaceModel;
