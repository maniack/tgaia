import {
  Badge,
  Button,
  Group,
  Paper,
  Select,
  Stack,
  Text,
  TextInput,
  Title,
} from "@mantine/core";
import {
  api,
  DataTable,
  Details,
  PageTitle,
  QueryStatus,
  ScopeSelect,
  scope,
  qs,
  time,
  useAPI,
  useRemember,
  useWorkspace,
  type Row,
  type Field,
} from "./core";
import { People } from "./System";
import model from "./workspace-model";
export function ContextPages() {
  const w = useWorkspace();
  if (w.route === "profiles")
    return (
      <Stack>
        <PageTitle
          title="People"
          description="Remembered facts. Permissions are managed under System → Users & access."
        />
        <People profiles />
      </Stack>
    );
  if (w.route === "bot-profiles")
    return (
      <Stack>
        <PageTitle title="Bot identity" />
        {(w.status?.runtime?.bot_profiles || []).map((b: Row) => (
          <Paper key={b.bot_id} withBorder p="md">
            <Title order={3}>{b.name || b.username || b.bot_id}</Title>
            <Badge>
              {b.context_included ? "In agent context" : "Not in context"}
            </Badge>
            {["username", "bio", "description", "avatar_description"].map(
              (k) => (
                <div key={k}>
                  <Text fw={600}>{k.replaceAll("_", " ")}</Text>
                  <Text>{b[k] || "Not set"}</Text>
                </div>
              ),
            )}
            <Text size="sm" c="dimmed">
              Refreshed {time(b.refreshed_at)}
            </Text>
          </Paper>
        ))}
      </Stack>
    );
  if (w.route === "behaviour") return <Corrections />;
  if (w.route === "knowledge") return <Memory />;
  return <Instructions key={w.route} />;
}
function Instructions() {
  const w = useWorkspace(),
    shared = w.route === "shared",
    reply = w.route === "chat-settings",
    s = reply ? w.selected : w.activeBot;
  const identity = s
    ? shared
      ? { agent_id: s.agent_id }
      : reply
        ? { agent_id: s.agent_id, bot_id: s.bot_id, chat_id: s.chat_id }
        : { agent_id: s.agent_id, bot_id: s.bot_id }
    : null;
  const endpoint = shared
    ? "/api/knowledge"
    : reply
      ? "/api/chat-behavior"
      : "/api/prompt";
  const q = useAPI(identity ? endpoint + "?" + qs(identity) : null, false);
  const limits = useAPI(
    reply && s ? "/api/prompt?" + qs(scope(s)) : null,
    false,
  );
  const data = q.data;
  const edit = () => {
    let fields: Field[] = shared
      ? [{ name: "content", label: "Shared knowledge", type: "area" }]
      : reply
        ? [
            {
              name: "group_response",
              label: "Group replies",
              type: "select",
              options: ["mentions", "all"].map((value) => ({
                value,
                label: value,
              })),
            },
            {
              name: "respond_to_bots",
              label: "Respond to other bots",
              type: "boolean",
            },
            {
              name: "loop_protection",
              label: "Loop protection",
              type: "boolean",
            },
            {
              name: "allow_skip",
              label: "Allow silent replies",
              type: "boolean",
            },
            {
              name: "auto_approve_corrections",
              label: "Automatically approve corrections",
              type: "boolean",
            },
            {
              name: "chat_tool_rounds",
              label: "Tool rounds cap (0 inherits)",
              type: "number",
            },
            {
              name: "chat_tool_calls",
              label: "Tool calls cap (0 inherits)",
              type: "number",
            },
          ]
        : [
            {
              name: "prompt",
              label: "Bot instructions",
              type: "area",
              description: "Empty uses the configured default prompt.",
            },
          ];
    const initial = Object.fromEntries(
      fields.map((f) => [f.name, data[f.name]]),
    );
    w.edit({
      title: shared
        ? "Edit shared knowledge"
        : reply
          ? "Edit reply rules"
          : "Edit instructions",
      initial,
      fields,
      save: (v: Row) =>
        api(endpoint, "POST", {
          ...identity,
          ...v,
          ...(shared || reply ? { version: data.version } : {}),
        }),
    });
  };
  return (
    <Stack>
      <PageTitle
        title={
          shared
            ? "Shared knowledge"
            : reply
              ? "Reply rules"
              : "Bot instructions"
        }
      />
      <ScopeSelect botOnly={!reply} />
      <QueryStatus query={q} />
      {data && (
        <>
          <Button w="fit-content" onClick={edit}>
            Edit {reply ? "reply rules" : shared ? "knowledge" : "instructions"}
          </Button>
          {reply ? (
            <>
              <DataTable
                rows={Object.entries(data)
                  .filter(
                    ([k]) =>
                      ![
                        "agent_id",
                        "bot_id",
                        "chat_id",
                        "version",
                        "kind",
                      ].includes(k),
                  )
                  .map(([name, value]) => ({ name, value }))}
                columns={[
                  {
                    label: "Setting",
                    render: (r) => r.name.replaceAll("_", " "),
                  },
                  { label: "Value", render: (r) => String(r.value) },
                ]}
              />
              {limits.data && (
                <Text>
                  Effective per reply:{" "}
                  {model.effectiveLimit(
                    limits.data.global_tool_rounds,
                    limits.data.tool_rounds,
                    data.chat_tool_rounds,
                  )}{" "}
                  rounds,{" "}
                  {model.effectiveLimit(
                    limits.data.global_tool_calls,
                    limits.data.tool_calls,
                    data.chat_tool_calls,
                  )}{" "}
                  calls.
                </Text>
              )}
              <Button variant="subtle" onClick={() => w.go("behaviour")}>
                Review corrections
              </Button>
            </>
          ) : (
            <Paper withBorder p="lg">
              <Text size="sm" c="dimmed">
                {shared
                  ? "Shared by the agent’s bots"
                  : data.preview_error || data.prompt_source}
              </Text>
              <div className="copy">
                {shared
                  ? data.content
                  : data.effective_prompt ||
                    data.prompt ||
                    "No base instruction available."}
              </div>
            </Paper>
          )}
          {!shared && !reply && (
            <Button
              variant="default"
              onClick={() =>
                w.run(async () => {
                  if (!w.selected) throw Error("Choose a conversation first.");
                  const sources = await api(
                    "/api/context-sources?" + qs(scope(w.selected)),
                  );
                  w.detail({
                    title: "Saved context sources — not an exact model request",
                    value: {
                      base_instruction: data.effective_prompt,
                      ...sources,
                    },
                  });
                })
              }
            >
              Inspect saved context sources
            </Button>
          )}
        </>
      )}
    </Stack>
  );
}
function Corrections() {
  const w = useWorkspace();
  const [search, setSearch] = useRemember("correction-search", ""),
    [status, setStatus] = useRemember("correction-status", ""),
    [chat, setChat] = useRemember("correction-chat", "");
  const agent = w.activeBot?.agent_id;
  const q = useAPI(
    agent ? "/api/corrections/all?agent_id=" + encodeURIComponent(agent) : null,
  );
  const rules: Row[] = q.data || [];
  return (
    <Stack>
      <PageTitle
        title="Behaviour corrections"
        description="Compare proposed rules and their evidence before approval."
      />
      <ScopeSelect botOnly />
      <Group grow className="filters">
        <TextInput
          label="Search rules or reasons"
          value={search}
          onChange={(e) => setSearch(e.currentTarget.value)}
        />
        <Select
          label="Status"
          value={status}
          onChange={(v) => setStatus(v || "")}
          data={[
            { value: "", label: "All statuses" },
            ...["pending", "approved", "disabled"].map((value) => ({
              value,
              label: value,
            })),
          ]}
        />
      </Group>
      <Select
        label="Chat"
        searchable
        value={chat}
        onChange={(v) => setChat(v || "")}
        data={[
          { value: "", label: "All chats" },
          ...Array.from(
            new Map(
              rules.map((r) => [
                String(r.chat_id),
                {
                  value: String(r.chat_id),
                  label: r.chat_title || `Chat ${r.chat_id}`,
                },
              ]),
            ).values(),
          ),
        ]}
      />
      <QueryStatus query={q} />
      <DataTable
        rows={rules.filter(
          (c) =>
            (!status || status === c.status) &&
            (!chat || String(c.chat_id) === chat) &&
            `${c.text} ${c.reason}`
              .toLowerCase()
              .includes(search.toLowerCase()),
        )}
        columns={[
          {
            label: "Correction",
            render: (c) => (
              <>
                <div className="copy">{c.text}</div>
                {model.similarCorrections(c, rules).length > 0 && (
                  <details>
                    <summary>Similar wording</summary>
                    <Text size="sm" c="dimmed">
                      Compare meaning and negation; suggestions do not change
                      rules.
                    </Text>
                    {model.similarCorrections(c, rules).map(({ rule }: any) => (
                      <Paper withBorder p="sm" key={rule.id}>
                        <Badge>{rule.status}</Badge>
                        <div className="copy">{rule.text}</div>
                        {!!rule.source_message_id && (
                          <Button
                            variant="subtle"
                            onClick={() =>
                              w.source(
                                { ...rule, thread_id: rule.source_thread_id },
                                rule.source_message_id,
                              )
                            }
                          >
                            Source message
                          </Button>
                        )}
                      </Paper>
                    ))}
                  </details>
                )}
              </>
            ),
          },
          {
            label: "Evidence",
            render: (c) => (
              <>
                <Text>{c.reason}</Text>
                {c.source_message_id ? (
                  <Button
                    variant="subtle"
                    onClick={() =>
                      w.source(
                        { ...c, thread_id: c.source_thread_id },
                        c.source_message_id,
                      )
                    }
                  >
                    Source message
                  </Button>
                ) : (
                  <Text size="sm" c="dimmed">
                    Source message not recorded.
                  </Text>
                )}
              </>
            ),
          },
          {
            label: "Context",
            render: (c) => (
              <>
                <Text>{w.scopeLabel(c)}</Text>
                <Badge>{c.status}</Badge>
                <Text size="sm">{time(c.created_at)}</Text>
              </>
            ),
          },
          {
            label: "Actions",
            render: (c) => (
              <Group>
                {["approve", "disable", "delete"]
                  .filter(
                    (a) =>
                      a === "delete" ||
                      c.status !== (a === "approve" ? "approved" : "disabled"),
                  )
                  .map((action) => (
                    <Button
                      key={action}
                      color={action === "delete" ? "red" : undefined}
                      variant="subtle"
                      onClick={() =>
                        w.confirm(action + " correction", "/api/corrections", {
                          agent_id: c.agent_id,
                          bot_id: c.bot_id,
                          chat_id: c.chat_id,
                          id: c.id,
                          version: c.version,
                          action,
                        })
                      }
                    >
                      {action}
                    </Button>
                  ))}
              </Group>
            ),
          },
        ]}
      />
    </Stack>
  );
}
function Memory() {
  const w = useWorkspace(),
    s = w.selected;
  const q = useAPI(s ? "/api/context?" + qs(scope(s)) : null);
  const [search, setSearch] = useRemember("memory/search", ""),
    [kind, setKind] = useRemember("memory/kind", ""),
    [date, setDate] = useRemember("memory/date", "");
  const data = q.data;
  const legacy = [
    data?.Summary?.content,
    ...(data?.Episodes || []).map((e: Row) => e.content),
  ]
    .filter(Boolean)
    .join("\n\n");
  const edit = (m: Row, fact = false) =>
    w.edit({
      title: fact ? "Edit remembered fact" : "Edit memory entry",
      initial: { content: m.content, date: m.date || "" },
      fields: [
        { name: "content", label: "Content", type: "area", required: true },
        ...(!fact && m.kind === "event"
          ? [{ name: "date", label: "Date (YYYY-MM-DD)" }]
          : []),
      ],
      save: (v: Row) =>
        api(fact ? "/api/memory" : "/api/memory/line", "PATCH", {
          agent_id: s.agent_id,
          bot_id: s.bot_id,
          chat_id: s.chat_id,
          ...(fact
            ? { source_message_id: m.source_message_id }
            : { id: m.id, date: v.date }),
          content: v.content,
        }),
    });
  return (
    <Stack>
      <PageTitle title="Conversation memory" />
      <ScopeSelect />
      <Group grow className="filters">
        <TextInput
          label="Search"
          value={search}
          onChange={(e) => setSearch(e.currentTarget.value)}
        />
        <Select
          label="Type"
          value={kind}
          onChange={(v) => setKind(v || "")}
          data={[
            { value: "", label: "All types" },
            ...["directive", "note", "event"].map((value) => ({
              value,
              label: value,
            })),
          ]}
        />
        <TextInput
          type="date"
          label="Since"
          value={date}
          onChange={(e) => setDate(e.currentTarget.value)}
        />
      </Group>
      <QueryStatus query={q} />
      {data && (
        <>
          <Text c="dimmed">
            {data.Summary?.pending_count || 0} recent messages not yet in
            long-term memory.
            {date ? " Undated notes and directives are hidden." : ""}
          </Text>
          {(data.Memory || [])
            .filter((m: Row) => model.matchesMemory(m, search, kind, date))
            .map((m: Row) => (
              <Paper withBorder p="md" key={m.id}>
                <Badge>{m.kind}</Badge>
                <Text size="sm" c="dimmed">
                  {m.date}
                </Text>
                <div className="copy">{m.content}</div>
                <Group>
                  <Button variant="subtle" onClick={() => edit(m)}>
                    Edit
                  </Button>
                  <Button
                    variant="subtle"
                    color="red"
                    onClick={() =>
                      w.confirm(
                        "Delete memory entry",
                        "/api/memory/line",
                        {
                          agent_id: s.agent_id,
                          bot_id: s.bot_id,
                          chat_id: s.chat_id,
                          id: m.id,
                        },
                        "DELETE",
                        "Removes this entry from future context; conversation history is unchanged.",
                      )
                    }
                  >
                    Delete
                  </Button>
                </Group>
              </Paper>
            ))}
          {legacy &&
            !kind &&
            !date &&
            legacy.toLowerCase().includes(search.toLowerCase()) && (
              <Details label="Legacy summary" value={legacy} />
            )}
          <Title order={3}>Remembered facts</Title>
          {(data.ExplicitMemories || [])
            .filter(
              (m: Row) =>
                !kind &&
                model.matchesMemory(
                  {
                    ...m,
                    date: new Date(m.created_at).toISOString().slice(0, 10),
                  },
                  search,
                  "",
                  date,
                ),
            )
            .map((m: Row) => (
              <Paper withBorder p="md" key={m.source_message_id}>
                <div className="copy">{m.content}</div>
                <Text size="sm" c="dimmed">
                  {m.created_by_name || m.created_by_username || m.created_by} ·{" "}
                  {time(m.created_at)}
                </Text>
                <Group>
                  <Button
                    variant="subtle"
                    onClick={() =>
                      w.source(
                        { ...s, thread_id: m.thread_id || 0 },
                        m.source_message_id,
                      )
                    }
                  >
                    Source message
                  </Button>
                  <Button variant="subtle" onClick={() => edit(m, true)}>
                    Edit
                  </Button>
                  <Button
                    variant="subtle"
                    color="red"
                    onClick={() =>
                      w.confirm(
                        "Forget fact",
                        "/api/memory",
                        {
                          ...scope(s),
                          thread_id: m.thread_id || 0,
                          source_message_id: m.source_message_id,
                        },
                        "DELETE",
                        "The source message remains in history.",
                      )
                    }
                  >
                    Forget
                  </Button>
                </Group>
              </Paper>
            ))}
          {!data.Memory?.length && !data.ExplicitMemories?.length && (
            <Text c="dimmed">No saved memory yet.</Text>
          )}
        </>
      )}
    </Stack>
  );
}
