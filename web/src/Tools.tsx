import { useEffect, useState, useMemo } from "react";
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
  Tree,
  useTree,
  type TreeNodeData,
} from "@mantine/core";
import {
  api,
  botLabel,
  DataTable,
  Details,
  PageTitle,
  QueryStatus,
  ScopeSelect,
  scope,
  scopeKey,
  qs,
  time,
  useAPI,
  useRemember,
  useWorkspace,
  type Row,
  type Field,
} from "./core";
import files from "./files-model";
import model from "./workspace-model";
export function ToolsPages() {
  const w = useWorkspace();
  return w.route === "files" ? (
    <Files />
  ) : w.route === "skills" ? (
    <Skills />
  ) : w.route === "tool-limits" ? (
    <Limits />
  ) : (
    <Integrations />
  );
}
function Limits() {
  const w = useWorkspace(),
    b = w.activeBot;
  const q = useAPI(
    b ? "/api/prompt?" + qs({ agent_id: b.agent_id, bot_id: b.bot_id }) : null,
    false,
  );
  const d = q.data;
  return (
    <Stack>
      <PageTitle
        title="Tool limits"
        description="Caps per reply. Zero inherits; positive caps can only reduce the global limit."
      />
      <ScopeSelect botOnly />
      <QueryStatus query={q} />
      {d && (
        <Paper p="lg" withBorder>
          <Text>
            Effective:{" "}
            {model.effectiveLimit(d.global_tool_rounds, d.tool_rounds)} rounds,{" "}
            {model.effectiveLimit(d.global_tool_calls, d.tool_calls)} calls.
          </Text>
          <Text c="dimmed">
            Worker global limits: {d.global_tool_rounds} rounds /{" "}
            {d.global_tool_calls} calls.
          </Text>
          <Button
            mt="md"
            onClick={() =>
              w.edit({
                title: "Bot tool limits",
                initial: {
                  tool_rounds: d.tool_rounds,
                  tool_calls: d.tool_calls,
                },
                fields: [
                  {
                    name: "tool_rounds",
                    label: "Rounds (0 inherits)",
                    type: "number",
                  },
                  {
                    name: "tool_calls",
                    label: "Calls (0 inherits)",
                    type: "number",
                  },
                ],
                save: (v: Row) =>
                  api("/api/bot-tool-limits", "POST", {
                    agent_id: b.agent_id,
                    bot_id: b.bot_id,
                    tool_rounds: Number(v.tool_rounds),
                    tool_calls: Number(v.tool_calls),
                  }),
              })
            }
          >
            Edit limits
          </Button>
          <Button variant="subtle" onClick={() => w.go("chat-settings")}>
            Conversation caps
          </Button>
        </Paper>
      )}
    </Stack>
  );
}
function Skills() {
  const w = useWorkspace(),
    b = w.activeBot;
  const [name, setName] = useRemember("skill/name/" + w.bot, ""),
    [version, setVersion] = useRemember("skill/version/" + w.bot, "");
  const params = b ? { agent_id: b.agent_id, bot_id: b.bot_id } : null;
  const q = useAPI(params ? "/api/skills?" + qs(params) : null);
  const versions = useAPI(
    params && name ? "/api/skills?" + qs({ ...params, name }) : null,
  );
  const current =
      (versions.data?.versions || []).find(
        (v: Row) => String(v.version) === version,
      ) || versions.data?.versions?.[0],
    latest = versions.data?.versions?.[0];
  return (
    <Stack>
      <PageTitle
        title="Skills"
        description="Reusable programs created by the agent, with versions and test results."
      />
      <ScopeSelect botOnly />
      <QueryStatus query={q} />
      <div className="split">
        <Stack>
          {(q.data?.skills || []).map((s: Row) => (
            <Button
              key={s.name}
              variant={s.name === name ? "light" : "default"}
              h="auto"
              py="md"
              onClick={() => {
                setName(s.name);
                setVersion("");
              }}
            >
              <Stack gap={3}>
                <Text>{s.name}</Text>
                <Text size="xs">
                  {s.status} · v{s.version}
                </Text>
              </Stack>
            </Button>
          ))}
          {q.data?.skills?.length === 0 && (
            <Text c="dimmed">
              No skills yet. The agent can create one for a reusable workflow.
            </Text>
          )}
        </Stack>
        <Stack>
          <QueryStatus query={versions} />
          {current && (
            <>
              <Title order={3}>{name}</Title>
              <Text>{current.description}</Text>
              <Select
                label="Version"
                value={String(current.version)}
                onChange={(v) => setVersion(v || "")}
                data={(versions.data.versions || []).map((v: Row) => ({
                  value: String(v.version),
                  label: `v${v.version} · ${v.status} · ${time(v.updated_at)}`,
                }))}
              />
              <Badge>{current.status}</Badge>
              <Details label="Starlark source" value={current.source} />
              <Details
                label="Test output"
                value={current.error || current.test_output}
              />
              <Group>
                {latest.status === "pending" &&
                  ["approve", "reject"].map((action) => (
                    <Button
                      key={action}
                      onClick={() =>
                        w.confirm(
                          action + " skill",
                          "/api/skills/" + action,
                          { ...params, name, version: latest.version },
                          "POST",
                          action === "approve"
                            ? "Moves this version to draft so the bot can test and activate it."
                            : "Permanently removes this version.",
                        )
                      }
                    >
                      {action}
                    </Button>
                  ))}
                <Button
                  color="red"
                  variant="subtle"
                  onClick={() =>
                    w.confirm(
                      "Delete skill",
                      "/api/skills",
                      { ...params, name },
                      "DELETE",
                      "All versions will be permanently removed.",
                    )
                  }
                >
                  Delete skill
                </Button>
              </Group>
            </>
          )}
        </Stack>
      </div>
    </Stack>
  );
}
function Files() {
  const w = useWorkspace(),
    s = w.selected;
  const [path, setPath] = useRemember("file/path", ""),
    [fileScope, setFileScope] = useRemember("file/scope", ""),
    [search, setSearch] = useRemember("file/search", "");
  const [cache, setCache] = useState<Record<string, Row[]>>({});
  const q = useAPI(s ? "/api/vfs?" + qs(scope(s)) : null);
  const chosen = !!s && fileScope === scopeKey(s) ? path : "";
  const read = useAPI(
    chosen ? "/api/vfs?" + qs({ ...scope(s), path: chosen }) : null,
  );
  const [expanded, setExpanded] = useRemember<Record<string, boolean>>(
    "file/expanded",
    {},
  );
  const tree = useTree({
    initialExpandedState: expanded,
    onNodeExpand: (value) => setExpanded((p) => ({ ...p, [value]: true })),
    onNodeCollapse: (value) => setExpanded((p) => ({ ...p, [value]: false })),
  });
  useEffect(() => {
    if (s && q.data)
      setCache((previous) => ({
        ...previous,
        [scopeKey(s)]: q.data.files || [],
      }));
  }, [q.data, s ? scopeKey(s) : ""]);
  const data: TreeNodeData[] = useMemo(
    () =>
      w.bots.map((b: Row) => {
        const scopes = w.chats
          .filter(
            (c: Row) => c.agent_id === b.agent_id && c.bot_id === b.bot_id,
          )
          .filter(
            (c: Row, i: number, a: Row[]) =>
              a.findIndex((x) => x.chat_id === c.chat_id) === i,
          );
        return {
          value: "bot/" + b.agent_id + "/" + b.bot_id,
          label: botLabel(b),
          children: scopes.map((c: Row) => {
            const key = scopeKey(c);
            const loaded =
              key === (s ? scopeKey(s) : "") ? q.data?.files : cache[key];
            const nodes = files.tree(
              files.matching(loaded || [], search),
            ).children;
            const convert = (node: any): TreeNodeData => ({
              value: key + "/" + node.path + (node.directory ? "/" : ""),
              label: node.name,
              nodeProps: {
                scope: c,
                path: node.directory ? null : "/" + node.path,
              },
              children: node.directory ? node.children.map(convert) : undefined,
            });
            return {
              value: "chat/" + key,
              label: c.title || "Chat " + c.chat_id,
              nodeProps: { scope: c, chat: true },
              hasChildren: true,
              children: nodes.map(convert),
            };
          }),
        };
      }),
    [w.bots, w.chats, q.data, cache, search, s ? scopeKey(s) : ""],
  );
  return (
    <Stack>
      <PageTitle
        title="Virtual files"
        description="Each bot has a directory. Chat subdirectories keep conversation files isolated."
      />
      <TextInput
        label="Find a file"
        placeholder="Name or path in loaded folders"
        value={search}
        onChange={(e) => {
          setSearch(e.currentTarget.value);
          if (e.currentTarget.value) tree.expandAllNodes();
        }}
      />
      <QueryStatus query={q} />
      <div className="split">
        <Paper p="sm" withBorder className="catalog">
          <Tree
            tree={tree}
            data={data}
            selectOnClick
            onKeyDownCapture={(e) => {
              if (e.key !== "Enter" && e.key !== " ") return;
              const value = (e.target as HTMLElement)
                .closest("[data-value]")
                ?.getAttribute("data-value");
              const find = (
                nodes: TreeNodeData[],
              ): TreeNodeData | undefined => {
                for (const n of nodes) {
                  if (n.value === value) return n;
                  const child = find(n.children || []);
                  if (child) return child;
                }
              };
              const node = find(data);
              if (!node) return;
              if (e.key === "Enter") {
                e.preventDefault();
                e.stopPropagation();
                tree.toggleExpanded(node.value);
              }
              tree.select(node.value);
              if (node.nodeProps?.scope) {
                w.setSelected(node.nodeProps.scope);
                if (node.nodeProps.path) {
                  setFileScope(scopeKey(node.nodeProps.scope));
                  setPath(node.nodeProps.path);
                }
              }
            }}
            renderNode={({ node, elementProps, hasChildren, expanded }) => (
              <Group
                {...elementProps}
                gap={6}
                wrap="nowrap"
                py={6}
                onClick={(e) => {
                  elementProps.onClick(e);
                  if (node.nodeProps?.scope) {
                    w.setSelected(node.nodeProps.scope);
                    if (node.nodeProps.path) {
                      setFileScope(scopeKey(node.nodeProps.scope));
                      setPath(node.nodeProps.path);
                    }
                  }
                }}
              >
                <Text span c="dimmed">
                  {hasChildren ? (expanded ? "▾" : "▸") : "·"}
                </Text>
                <Text span size="sm" style={{ overflowWrap: "anywhere" }}>
                  {node.label}
                </Text>
              </Group>
            )}
          />
        </Paper>
        <Paper withBorder p="md" className="file-preview">
          <QueryStatus query={read} />
          {read.data?.file ? (
            <>
              <Title order={3}>{chosen}</Title>
              <Text size="sm" c="dimmed">
                {read.data.file.mime_type} · v{read.data.file.version} ·{" "}
                {time(read.data.file.updated_at)}
              </Text>
              <pre className="copy code">{read.data.file.content}</pre>
              <Button
                variant="subtle"
                color="red"
                onClick={() =>
                  w.confirm(
                    "Delete file",
                    "/api/vfs",
                    { ...scope(s), path: chosen },
                    "DELETE",
                    `${chosen} will be permanently deleted.`,
                  )
                }
              >
                Delete file
              </Button>
            </>
          ) : (
            <Text c="dimmed">
              Choose a chat folder, then a file. Empty folders have no saved
              files yet.
            </Text>
          )}
        </Paper>
      </div>
    </Stack>
  );
}
function Integrations() {
  const w = useWorkspace();
  const [selected, setScope] = useRemember("mcp/scope", "shared");
  const q = useAPI("/api/mcp?scope=" + selected);
  const [checks, setChecks] = useState<Record<string, string>>({});
  const d = q.data;
  const edit = (definition?: Row) => {
    const r = definition || {};
    w.edit({
      title: r.name ? "Edit integration" : "Add integration",
      initial: {
        name: r.name || "",
        enabled: r.enabled || false,
        transport: r.transport || "http",
        url: r.url || "",
        command: r.command || "",
        args: JSON.stringify(r.args || []),
        token: "",
        clear_token: false,
        env: "",
        bots: (r.bots || []).join(", "),
        tools: (r.tools || []).join(", "),
      },
      fields: [
        { name: "name", label: "Name", required: true },
        { name: "enabled", label: "Enabled", type: "boolean" },
        {
          name: "transport",
          label: "Transport",
          type: "select",
          options: ["http", "sse", "stdio"].map((value) => ({
            value,
            label: value,
          })),
        },
        { name: "url", label: "Remote endpoint URL" },
        {
          name: "token",
          label: "Replacement token (empty keeps existing)",
          type: "password",
        },
        { name: "clear_token", label: "Clear existing token", type: "boolean" },
        { name: "command", label: "Local command (stdio)" },
        { name: "args", label: "Arguments (JSON array, stdio)" },
        {
          name: "env",
          label: "Replacement environment (JSON object, stdio)",
          type: "password",
        },
        {
          name: "bots",
          label: "Bot aliases (comma-separated)",
          description: "Available: " + (d.bots || []).join(", "),
        },
        { name: "tools", label: "Allowed tools (comma-separated)" },
      ],
      save: (v: Row) => {
        const local = v.transport === "stdio",
          split = (s: string) =>
            s
              .split(",")
              .map((x) => x.trim())
              .filter(Boolean);
        if (r.name && v.name !== r.name)
          throw Error("An existing integration name cannot be changed.");
        return api("/api/mcp", "POST", {
          scope: d.scope,
          version: d.version,
          replace_token: local || !!v.token || v.clear_token,
          replace_env: !local || !!v.env,
          definition: {
            name: v.name,
            enabled: v.enabled,
            transport: v.transport,
            url: local ? "" : v.url,
            command: local ? v.command : "",
            args: local ? JSON.parse(v.args || "[]") : [],
            token: local ? "" : v.token,
            env: local ? JSON.parse(v.env || "{}") : {},
            bots: split(v.bots),
            tools: split(v.tools),
          },
        });
      },
    });
  };
  return (
    <Stack>
      <PageTitle
        title="Integrations"
        description="Configured connections; connectivity is checked only when you request tool discovery."
      >
        <Button disabled={!d} onClick={() => edit()}>
          Add server
        </Button>
      </PageTitle>
      <Select
        label="Scope"
        value={selected}
        onChange={(v) => setScope(v || "shared")}
        data={[
          { value: "shared", label: "Shared" },
          { value: "worker", label: "Worker" },
        ]}
      />
      <QueryStatus query={q} />
      {d && (
        <>
          <Text c="dimmed">
            {d.overridden ? "Database override" : "Inherited configuration"}
          </Text>
          <DataTable
            rows={(d.servers || []).map((r: Row) => ({
              ...r.definition,
              source: r,
            }))}
            columns={[
              {
                label: "Server",
                render: (r) => (
                  <>
                    {r.name}
                    <Text size="sm">{r.transport}</Text>
                  </>
                ),
              },
              {
                label: "Access",
                render: (r) => (
                  <>
                    Bots: {(r.bots || []).join(", ") || "none"}
                    <Text>Tools: {(r.tools || []).join(", ") || "none"}</Text>
                  </>
                ),
              },
              {
                label: "Status",
                render: (r) => (
                  <>
                    <Badge>{r.enabled ? "Configured" : "Disabled"}</Badge>
                    <Text size="sm">
                      {checks[d.version + "/" + r.name] ||
                        "Not checked in this session"}
                    </Text>
                  </>
                ),
              },
              {
                label: "Actions",
                render: (r) => (
                  <Group>
                    <Button variant="light" onClick={() => edit(r)}>
                      Edit
                    </Button>
                    <Button
                      variant="subtle"
                      onClick={() =>
                        w.run(async () => {
                          const result = await api("/api/mcp/probe", "POST", {
                            scope: d.scope,
                            name: r.name,
                          });
                          setChecks((prev) => ({
                            ...prev,
                            [d.version + "/" + r.name]:
                              "Discovered " +
                              (result.tools || []).length +
                              " tools at " +
                              new Date().toLocaleTimeString(),
                          }));
                          w.detail({
                            title: "Discovered tools",
                            value: (result.tools || []).map((t: Row) => ({
                              name: t.function.name,
                              description: t.function.description,
                            })),
                          });
                        })
                      }
                    >
                      Discover tools
                    </Button>
                    <Button
                      color="red"
                      variant="subtle"
                      onClick={() =>
                        w.confirm(
                          "Remove server",
                          "/api/mcp",
                          { scope: d.scope, name: r.name, version: d.version },
                          "DELETE",
                          "Its tools will no longer be available.",
                        )
                      }
                    >
                      Remove
                    </Button>
                  </Group>
                ),
              },
            ]}
          />
          {d.overridden && (
            <Button
              variant="default"
              onClick={() =>
                w.confirm(
                  "Reset integrations",
                  "/api/settings",
                  { scope: d.scope, name: "mcp.servers", version: d.version },
                  "DELETE",
                  "Configuration-file servers will apply again.",
                )
              }
            >
              Reset to configuration
            </Button>
          )}
        </>
      )}
    </Stack>
  );
}
