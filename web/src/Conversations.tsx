import { Component, createRef, useState, type ReactNode } from "react";
import {
  Badge,
  Button,
  Group,
  Menu,
  Paper,
  ScrollArea,
  Select,
  Stack,
  Text,
  TextInput,
  Title,
} from "@mantine/core";
import {
  api,
  botLabel,
  chatKey,
  scope,
  scopeKey,
  qs,
  time,
  useAPI,
  useList,
  useRemember,
  useWorkspace,
  QueryStatus,
  type Row,
} from "./core";
import { DeliveryActions } from "./System";
const positions = new Map<string, number>();
export class ReadingPane extends Component<
  { identity: string; children: ReactNode },
  {},
  any
> {
  ref = createRef<HTMLDivElement>();
  componentDidMount() {
    const el = this.ref.current!;
    el.scrollTop = positions.get(this.props.identity) ?? el.scrollHeight;
  }
  componentWillUnmount() {
    if (this.ref.current)
      positions.set(this.props.identity, this.ref.current.scrollTop);
  }
  getSnapshotBeforeUpdate() {
    const el = this.ref.current!;
    const rect = el.getBoundingClientRect();
    const anchor = Array.from(
      el.querySelectorAll<HTMLElement>("[data-message]"),
    ).find((row) => row.getBoundingClientRect().bottom >= rect.top);
    return {
      bottom: el.scrollHeight - el.scrollTop - el.clientHeight < 32,
      top: el.scrollTop,
      anchor: anchor?.dataset.message,
      offset: anchor ? anchor.getBoundingClientRect().top - rect.top : 0,
    };
  }
  componentDidUpdate(_: any, __: any, snapshot: any) {
    const el = this.ref.current!;
    if (snapshot.bottom) {
      el.scrollTop = el.scrollHeight;
      return;
    }
    const anchor = Array.from(
      el.querySelectorAll<HTMLElement>("[data-message]"),
    ).find((row) => row.dataset.message === snapshot.anchor);
    el.scrollTop = anchor
      ? el.scrollTop +
        anchor.getBoundingClientRect().top -
        el.getBoundingClientRect().top -
        snapshot.offset
      : snapshot.top;
  }
  render() {
    return (
      <div
        ref={this.ref}
        className="history"
        role="region"
        aria-label="Conversation history"
        tabIndex={0}
      >
        {this.props.children}
      </div>
    );
  }
}
export function Conversations() {
  const w = useWorkspace();
  const [search, setSearch] = useRemember("chat-search", ""),
    [open, setOpen] = useRemember("chat-open", false);
  const groups = new Map<string, Row[]>();
  for (const c of w.chats) {
    const key = chatKey(c);
    if (!groups.has(key)) groups.set(key, []);
    groups.get(key)!.push(c);
  }
  const selected = w.selected;
  return (
    <div className={"split chat-shell" + (open && selected ? " has-chat" : "")}>
      <div className="chat-list">
        <Title order={2} mb="md">
          Conversations
        </Title>
        <TextInput
          label="Find a chat"
          placeholder="Name or chat ID"
          value={search}
          onChange={(e) => setSearch(e.currentTarget.value)}
          mb="sm"
        />
        <ScrollArea type="auto" style={{ flex: 1 }}>
          <Stack gap="xs">
            {[...groups.entries()]
              .filter(([, scopes]) =>
                scopes.some((c) =>
                  `${c.title} ${c.chat_id}`
                    .toLowerCase()
                    .includes(search.toLowerCase()),
                ),
              )
              .map(([key, scopes]) => (
                <Button
                  key={key}
                  variant={
                    selected && chatKey(selected) === key ? "light" : "subtle"
                  }
                  fullWidth
                  justify="start"
                  h="auto"
                  py="md"
                  onClick={() => {
                    w.setSelected(
                      scopes.find((c) => c.bot_id === selected?.bot_id) ||
                        scopes[0],
                    );
                    setOpen(true);
                  }}
                >
                  <Stack gap={3} align="start">
                    <Text lineClamp={1}>
                      {scopes[0].title || scopes[0].chat_id}
                    </Text>
                    <Text size="xs" c="dimmed">
                      {scopes.length} bot{scopes.length === 1 ? "" : "s"}
                      {scopes[0].thread_id
                        ? " · Topic " + scopes[0].thread_id
                        : ""}
                    </Text>
                  </Stack>
                </Button>
              ))}
          </Stack>
          {!groups.size && (
            <Text c="dimmed">
              Conversations appear after the first message.
            </Text>
          )}
        </ScrollArea>
        {w.state.mock_telegram && (
          <Button
            mt="sm"
            variant="default"
            onClick={() =>
              w.edit({
                title: "Local test event",
                initial: {
                  bot_id: selected?.bot_id || w.activeBot?.bot_id,
                  chat_id: selected?.chat_id || 101,
                  user_id: 501,
                  name: "UI Test",
                  username: "",
                  language_code: "en",
                  is_premium: false,
                  is_bot: false,
                  chat_type: "private",
                  reply_to_message_id: 0,
                  text: "",
                },
                fields: [
                  { name: "bot_id", label: "Bot ID", type: "number" },
                  { name: "chat_id", label: "Chat ID", type: "number" },
                  { name: "user_id", label: "User ID", type: "number" },
                  { name: "name", label: "Name" },
                  { name: "username", label: "Username" },
                  { name: "language_code", label: "Language" },
                  {
                    name: "chat_type",
                    label: "Chat type",
                    type: "select",
                    options: ["private", "group", "supergroup"].map(
                      (value) => ({ value, label: value }),
                    ),
                  },
                  {
                    name: "reply_to_message_id",
                    label: "Reply to message ID",
                    type: "number",
                  },
                  { name: "is_bot", label: "Sender is a bot", type: "boolean" },
                  {
                    name: "is_premium",
                    label: "Premium user",
                    type: "boolean",
                  },
                  {
                    name: "text",
                    label: "Message",
                    type: "area",
                    required: true,
                  },
                ],
                save: (v: Row) => api("/api/demo-message", "POST", v),
              })
            }
          >
            Send local test event
          </Button>
        )}
      </div>
      {selected ? (
        <Conversation
          key={scopeKey(selected)}
          selected={selected}
          scopes={groups.get(chatKey(selected)) || [selected]}
          back={() => setOpen(false)}
        />
      ) : (
        <Paper withBorder p="xl">
          <Text>Select a conversation to read its history.</Text>
        </Paper>
      )}
    </div>
  );
}
function Conversation({
  selected,
  scopes,
  back,
}: {
  selected: Row;
  scopes: Row[];
  back: () => void;
}) {
  const w = useWorkspace();
  const history = useList("history", scope(selected));
  const deliveries = useAPI("/api/lists/deliveries?" + qs({ limit: 100 }));
  const related = (deliveries.data?.items || []).filter(
    (d: Row) =>
      d.agent_id === selected.agent_id &&
      d.bot_id === selected.bot_id &&
      d.chat_id === selected.chat_id &&
      (!selected.is_forum || (d.thread_id || 0) === (selected.thread_id || 0)),
  );
  return (
    <div className="chat-content">
      <div className="chat-head">
        <Group justify="space-between">
          <Button hiddenFrom="sm" variant="subtle" onClick={back}>
            Back to chats
          </Button>
          <Title order={3}>{selected.title || selected.chat_id}</Title>
          <Menu>
            <Menu.Target>
              <Button variant="default">Actions</Button>
            </Menu.Target>
            <Menu.Dropdown>
              {[
                ["chat-settings", "Reply rules"],
                ["knowledge", "Memory"],
                ["files", "Files"],
                ["tasks", "Scheduled tasks"],
              ].map(([route, label]) => (
                <Menu.Item key={route} onClick={() => w.go(route)}>
                  {label}
                </Menu.Item>
              ))}
              <Menu.Item
                color={selected.blocked ? undefined : "red"}
                onClick={() =>
                  w.confirm(
                    selected.blocked
                      ? "Unblock conversation"
                      : "Block conversation",
                    "/api/chat-block",
                    {
                      agent_id: selected.agent_id,
                      bot_id: selected.bot_id,
                      chat_id: selected.chat_id,
                      blocked: !selected.blocked,
                    },
                    "POST",
                    "Blocking stops replies and pauses pending tasks in this conversation.",
                  )
                }
              >
                {selected.blocked ? "Unblock" : "Block"}
              </Menu.Item>
            </Menu.Dropdown>
          </Menu>
        </Group>
        <Select
          mt="sm"
          label="History of bot"
          data={scopes.map((c) => ({ value: scopeKey(c), label: botLabel(c) }))}
          value={scopeKey(selected)}
          onChange={(value) =>
            w.setSelected(scopes.find((c) => scopeKey(c) === value))
          }
          allowDeselect={false}
        />
      </div>
      <QueryStatus query={history} />
      <ReadingPane key={scopeKey(selected)} identity={scopeKey(selected)}>
        {[...history.items].reverse().map((m) => {
          const delivery =
            m.role === "assistant"
              ? related.find((d: Row) => d.message_id === m.message_id)
              : null;
          return (
            <article
              data-message={m.id}
              key={m.id}
              className={"message " + m.role}
            >
              <Group justify="space-between">
                <Text size="xs" c="dimmed">
                  {m.role === "assistant"
                    ? botLabel(selected)
                    : m.name || m.username || `User ${m.user_id}`}
                  {m.is_bot ? " · bot" : ""} · {time(m.sent_at)}
                </Text>
                {delivery && (
                  <Badge size="xs">
                    {delivery.resolution || delivery.state}
                  </Badge>
                )}
              </Group>
              <div className="copy">{m.text}</div>
              {m.media_text && (
                <details>
                  <summary>Image description</summary>
                  <div className="copy">{m.media_text}</div>
                </details>
              )}
              {delivery && <DeliveryActions item={delivery} />}
            </article>
          );
        })}
        {related
          .filter((d: Row) => d.state !== "sent")
          .map((d: Row) => (
            <article
              key={"delivery/" + d.job_id + "/" + d.part}
              className="message assistant"
            >
              <Badge color="orange">{d.resolution || d.state}</Badge>
              <div className="copy">{d.text}</div>
              <DeliveryActions item={d} />
            </article>
          ))}
        {!history.items.length && !history.isPending && (
          <Text c="dimmed">No messages yet.</Text>
        )}
      </ReadingPane>
      <div className="history-tools">
        {history.pager}
        <Text size="xs" c="dimmed">
          Newest page first. Each bot keeps its own history.
        </Text>
      </div>
    </div>
  );
}
