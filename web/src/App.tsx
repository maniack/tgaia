import { useEffect, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import {
  AppShell,
  Alert,
  Anchor,
  Button,
  Burger,
  Group,
  Modal,
  NavLink,
  ScrollArea,
  Select,
  Stack,
  Text,
  Title,
  Badge,
} from "@mantine/core";
import {
  IconMessage,
  IconClock,
  IconBrain,
  IconSettings,
  IconPlug,
  IconActivity,
  IconRefresh,
} from "@tabler/icons-react";
import {
  Workspace,
  allPages,
  api,
  botLabel,
  client,
  Details,
  EditorModal,
  QueryStatus,
  scope,
  scopeKey,
  useAPI,
  useRemember,
  type Row,
  type Editor,
} from "./core";
import { Conversations } from "./Conversations";
import { SystemPages, JobDetail, SourceDetail } from "./System";
import { ContextPages } from "./Context";
import { ToolsPages } from "./Tools";
import { Tasks } from "./Tasks";
const groups = [
  { title: "Overview", icon: IconActivity, routes: [["status", "Overview"]] },
  {
    title: "Conversations",
    icon: IconMessage,
    routes: [
      ["conversations", "Conversations"],
      ["chat-settings", "Reply rules"],
    ],
  },
  {
    title: "Scheduled tasks",
    icon: IconClock,
    routes: [["tasks", "Scheduled tasks"]],
  },
  {
    title: "Agent context",
    icon: IconBrain,
    routes: [
      ["instructions", "Instructions"],
      ["behaviour", "Corrections"],
      ["knowledge", "Conversation memory"],
      ["profiles", "People"],
      ["shared", "Shared knowledge"],
      ["bot-profiles", "Bot identity"],
    ],
  },
  {
    title: "Tools & files",
    icon: IconPlug,
    routes: [
      ["mcp", "Integrations"],
      ["skills", "Skills"],
      ["files", "Virtual files"],
      ["tool-limits", "Tool limits"],
    ],
  },
  {
    title: "System",
    icon: IconSettings,
    routes: [
      ["settings", "Runtime"],
      ["people", "Users & access"],
      ["capabilities", "Components"],
      ["jobs", "Jobs"],
      ["outgoing", "Deliveries"],
      ["outcomes", "Tool calls"],
      ["audit", "Audit log"],
    ],
  },
];
const known = new Set(groups.flatMap((g) => g.routes.map(([id]) => id)));
export default function App() {
  const [route, setRoute] = useState(
      known.has(location.hash.slice(1)) ? location.hash.slice(1) : "status",
    ),
    [opened, setOpened] = useState(false);
  useEffect(() => {
    const change = () =>
      setRoute(
        known.has(location.hash.slice(1)) ? location.hash.slice(1) : "status",
      );
    window.addEventListener("hashchange", change);
    return () => window.removeEventListener("hashchange", change);
  }, []);
  const state = useAPI("/api/state"),
    status = useAPI("/api/status");
  const chatsQuery = useQuery({
    queryKey: ["all-chats"],
    queryFn: ({ signal }) => allPages("chats", signal),
    refetchInterval: 15000,
  });
  const botsQuery = useQuery({
    queryKey: ["all-bots"],
    queryFn: ({ signal }) => allPages("bots", signal),
    refetchInterval: 30000,
  });
  const profiles = status.data?.runtime?.bot_profiles || [];
  const enrich = (r: Row) => ({
    ...r,
    ...Object.fromEntries(
      Object.entries({
        bot_name: profiles.find(
          (p: Row) =>
            String(p.bot_id) === String(r.bot_id) &&
            (!p.agent_id || p.agent_id === r.agent_id),
        )?.name,
        bot_username: profiles.find(
          (p: Row) =>
            String(p.bot_id) === String(r.bot_id) &&
            (!p.agent_id || p.agent_id === r.agent_id),
        )?.username,
      }).filter(([, v]) => v),
    ),
  });
  const chats = (chatsQuery.data || []).map(enrich),
    bots = (botsQuery.data || []).map(enrich);
  const [selectedID, setSelectedID] = useRemember<string | null>(
      "selected",
      null,
    ),
    [bot, setBot] = useRemember("bot", "");
  const selected = chats.find((c: Row) => scopeKey(c) === selectedID) || null;
  const activeBot =
    bots.find((b: Row) => `${b.agent_id}/${b.bot_id}` === bot) || bots[0];
  const current =
    selected ||
    chats.find(
      (c: Row) =>
        c.agent_id === activeBot?.agent_id && c.bot_id === activeBot?.bot_id,
    ) ||
    null;
  const [editor, setEditor] = useState<Editor | null>(null),
    [job, setJob] = useState<number | null>(null),
    [source, setSource] = useState<Row | null>(null),
    [detail, setDetail] = useState<{ title: string; value: any } | null>(null),
    [error, setError] = useState("");
  const go = (id: string) => {
    location.hash = id;
    setOpened(false);
  };
  const [chatOpen, setChatOpen] = useRemember("chat-open", false);
  const setSelected = (s: Row | null) => {
    if (s) setChatOpen(true);
    setSelectedID(s ? scopeKey(s) : null);
    if (s) setBot(`${s.agent_id}/${s.bot_id}`);
  };
  const selectBot = (value: string) => {
    setBot(value);
    const matches = chats.filter(
      (c: Row) => `${c.agent_id}/${c.bot_id}` === value,
    );
    const match =
      matches.find(
        (c: Row) =>
          selected &&
          c.chat_id === selected.chat_id &&
          (c.thread_id || 0) === (selected.thread_id || 0),
      ) || matches[0];
    setSelectedID(match ? scopeKey(match) : null);
  };
  const run = async (fn: () => Promise<any>) => {
    try {
      setError("");
      await fn();
      await client.invalidateQueries();
    } catch (e) {
      setError(String(e));
    }
  };
  const confirm = (
    title: string,
    path: string,
    body: Row,
    method = "POST",
    description = "This changes the selected record.",
  ) =>
    setEditor({
      title,
      initial: body,
      fields: [],
      confirm: description,
      actionLabel: title,
      save: (v) => api(path, method, v),
    });
  const w = {
    route,
    go,
    chatOpen,
    setChatOpen,
    state: state.data,
    status: status.data,
    chats,
    bots,
    selected: current,
    setSelected,
    bot: activeBot ? `${activeBot.agent_id}/${activeBot.bot_id}` : "",
    activeBot,
    selectBot,
    edit: setEditor,
    job: setJob,
    source: (s: Row, id: number) => setSource({ ...scope(s), message_id: id }),
    detail: setDetail,
    run,
    confirm,
    scopeLabel: (r: Row) =>
      `${r.chat_title || chats.find((c: Row) => c.agent_id === r.agent_id && c.bot_id === r.bot_id && c.chat_id === r.chat_id)?.title || "Chat " + r.chat_id} · ${botLabel(enrich(r))}`,
  };
  const group = groups.find((g) => g.routes.some(([id]) => id === route))!;
  useEffect(() => {
    document.title = group.title + " · tgaia";
  }, [group.title]);
  return (
    <Workspace.Provider value={w}>
      <AppShell
        header={{ height: 64 }}
        navbar={{
          width: 236,
          breakpoint: "sm",
          collapsed: { mobile: !opened },
        }}
        padding="md"
      >
        <AppShell.Header>
          <Group
            h="100%"
            px="md"
            justify="space-between"
            wrap="nowrap"
            gap="xs"
          >
            <Group wrap="nowrap" gap="xs">
              <Burger
                opened={opened}
                onClick={() => setOpened(!opened)}
                hiddenFrom="sm"
                size="sm"
                aria-label="Toggle navigation"
              />
              <Title order={1} size="h3">
                tgaia
              </Title>
              <Text c="dimmed" visibleFrom="sm">
                {group.title}
              </Text>
            </Group>
            <Group wrap="nowrap" gap="xs">
              <Badge variant="light">
                {state.data?.mock_telegram ? "Local preview" : "Workspace"}
              </Badge>
              <Button
                variant="subtle"
                aria-label="Refresh"
                leftSection={<IconRefresh size={16} />}
                onClick={() => client.invalidateQueries()}
              >
                <Text component="span" visibleFrom="sm" size="sm">
                  Refresh
                </Text>
              </Button>
            </Group>
          </Group>
        </AppShell.Header>
        <AppShell.Navbar p="sm">
          <ScrollArea h="100%">
            {groups.map((g) => (
              <div key={g.title}>
                <NavLink
                  label={g.title}
                  leftSection={<g.icon size={19} />}
                  active={g === group}
                  onClick={() => go(g.routes[0][0])}
                />
                {g === group &&
                  g.routes.length > 1 &&
                  g.routes.map(([id, label]) => (
                    <NavLink
                      key={id}
                      label={label}
                      active={route === id}
                      pl="xl"
                      onClick={() => go(id)}
                    />
                  ))}
              </div>
            ))}
            <Anchor href="/legacy/" size="sm" display="block" mt="xl">
              Previous interface
            </Anchor>
          </ScrollArea>
        </AppShell.Navbar>
        <AppShell.Main>
          <a
            className="skip"
            href="#workspace-content"
            onClick={(e) => {
              e.preventDefault();
              document.getElementById("workspace-content")?.focus();
            }}
          >
            Skip to content
          </a>
          <main id="workspace-content" tabIndex={-1}>
            <Stack gap="lg">
              {error && (
                <Alert color="red" withCloseButton onClose={() => setError("")}>
                  {error}
                </Alert>
              )}
              <QueryStatus query={state} />
              <QueryStatus query={chatsQuery} />
              {state.data &&
                (route === "conversations" ? (
                  <Conversations />
                ) : route === "tasks" ? (
                  <Tasks />
                ) : groups[3].routes.some(([id]) => id === route) ||
                  route === "chat-settings" ? (
                  <ContextPages key={route} />
                ) : groups[4].routes.some(([id]) => id === route) ? (
                  <ToolsPages key={route} />
                ) : (
                  <SystemPages key={route} />
                ))}
            </Stack>
          </main>
        </AppShell.Main>
      </AppShell>
      <EditorModal editor={editor} close={() => setEditor(null)} />
      <Modal
        opened={job !== null}
        onClose={() => setJob(null)}
        title={`Job ${job}`}
        size="xl"
      >
        {job !== null && <JobDetail id={job} />}
      </Modal>
      <Modal
        opened={!!source}
        onClose={() => setSource(null)}
        title="Source message"
        size="lg"
      >
        {source && <SourceDetail source={source} />}
      </Modal>
      <Modal
        opened={!!detail}
        onClose={() => setDetail(null)}
        title={detail?.title}
        size="xl"
      >
        <Details label="Details" value={detail?.value} />
      </Modal>
    </Workspace.Provider>
  );
}
