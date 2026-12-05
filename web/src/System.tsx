import model from "./workspace-model";
import { useState } from "react";
import {
  Alert,
  Badge,
  Button,
  Group,
  Menu,
  Paper,
  Select,
  SimpleGrid,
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
  qs,
  scope,
  time,
  useAPI,
  useList,
  useRemember,
  useWorkspace,
  type Row,
} from "./core";
export const jobKinds: Row = {
  respond: "Reply to message",
  compact: "Memory compaction",
  compact_session: "Session compaction",
  review_behavior: "Behavior review",
  message_action: "Message action",
  media: "Media",
  failure_notice: "Failure notice",
};
const failureLabels: Row = {
  llm_timeout: "Model timed out",
  llm_429: "Model rate limit",
  llm_http_5xx: "Model unavailable",
  llm_http_4xx: "Model rejected request",
  llm_network: "Model connection failed",
  llm_truncated: "Model output truncated",
  llm_invalid: "Invalid model response",
  llm_budget: "Model context too large",
  embedding_timeout: "Memory processing timed out",
  embedding_failed: "Memory processing failed",
  mcp_timeout: "Tool timed out",
  mcp_failed: "Tool failed",
  quota: "Quota reached",
  budget: "Operation limit reached",
  panic: "Worker panic",
  job_timeout: "Job timed out",
  canceled: "Job canceled",
  lease_lost: "Worker lease lost",
  handler_error: "Worker error",
  other: "Worker error",
};
const failureLabel = (item: Row) =>
  failureLabels[item?.failure_class] ||
  item?.failure_class?.replaceAll("_", " ") ||
  "Unknown failure";

const pretty = (s: string) => String(s || "").replaceAll("_", " ");
export function SourceDetail({ source }: { source: Row }) {
  const q = useAPI("/api/source-message?" + qs(source), false);
  return (
    <Stack>
      <QueryStatus query={q} />
      {q.data && (
        <>
          <Text c="dimmed">
            Message {q.data.message_id} · {time(q.data.sent_at)}
          </Text>
          <div className="copy">{q.data.text}</div>
        </>
      )}
    </Stack>
  );
}
export function JobDetail({ id }: { id: number }) {
  const w = useWorkspace(),
    q = useAPI("/api/jobs/" + id);
  if (!q.data) return <QueryStatus query={q} />;
  const { job, source, tools, deliveries } = q.data;
  return (
    <Stack>
      <QueryStatus query={q} />
      <Title order={3}>{jobKinds[job.kind] || job.kind}</Title>
      <Text>{w.scopeLabel(job)}</Text>
      <Group>
        <Badge>{job.status}</Badge>
        <Text>
          {job.attempts}/{job.max_attempts} attempts · {job.phase}
        </Text>
      </Group>
      {job.failure_class && (
        <Alert color="orange">
          {failureLabel(job)}
          {job.status === "dead" ? " · No automatic retry scheduled." : ""}
        </Alert>
      )}
      <Text size="sm" c="dimmed">
        Latest state and attempt count are stored; a per-attempt log is not
        available.
      </Text>
      <Title order={4}>Original request</Title>
      {source.map((m: Row) => (
        <div key={m.message_id} className="copy">
          {m.text}
        </div>
      ))}
      <Details label="Payload" value={job.payload} />
      <Title order={4}>Tool calls</Title>
      {tools.length ? (
        tools.map((t: Row) => (
          <Paper key={t.step} withBorder p="sm">
            <Badge>{t.resolution || t.state}</Badge>
            <Details label={t.step + " request"} value={t.request} />
            <Details label="Result" value={t.result} />
          </Paper>
        ))
      ) : (
        <Text c="dimmed">No persisted calls.</Text>
      )}
      <Title order={4}>Delivery</Title>
      {deliveries.map((d: Row) => (
        <Paper key={d.job_id + "/" + d.part} withBorder p="sm">
          <Badge>
            {d.kind === "failure_notice" ? "Failure notification" : d.state}
          </Badge>
          <div className="copy">{d.text}</div>
        </Paper>
      ))}
      <Group>
        <Button
          variant="default"
          onClick={() => {
            w.setSelected(
              w.chats.find(
                (c: Row) =>
                  c.agent_id === job.agent_id &&
                  c.bot_id === job.bot_id &&
                  c.chat_id === job.chat_id &&
                  (c.thread_id || 0) === (job.thread_id || 0),
              ),
            );
            w.job(null);
            w.go("conversations");
          }}
        >
          Open conversation
        </Button>
        <JobActions job={job} />
      </Group>
    </Stack>
  );
}
function JobActions({ job }: { job: Row }) {
  const w = useWorkspace();
  const scopeBody = {
    agent_id: job.agent_id,
    bot_id: job.bot_id,
    chat_id: job.chat_id,
  };
  return (
    <Menu>
      <Menu.Target>
        <Button variant="default">Job actions</Button>
      </Menu.Target>
      <Menu.Dropdown>
        {job.status === "dead" && (
          <Menu.Item
            onClick={() =>
              w.confirm(
                "Replay unfinished work",
                "/api/queue-replay",
                { job_id: job.id },
                "POST",
                "Completed steps are reused. Unfinished work may call tools or send a message.",
              )
            }
          >
            Replay
          </Menu.Item>
        )}
        {["pending", "retry"].includes(job.status) && (
          <>
            <Menu.Item
              onClick={() =>
                w.run(() => api("/api/queue-boost", "POST", { job_id: job.id }))
              }
            >
              Run next
            </Menu.Item>
            <Menu.Item
              color="red"
              onClick={() =>
                w.confirm("Cancel job", "/api/queue-cancel", { job_id: job.id })
              }
            >
              Cancel
            </Menu.Item>
          </>
        )}
        <Menu.Item
          onClick={() =>
            w.confirm(
              job.scope_paused ? "Resume scope" : "Pause scope",
              job.scope_paused ? "/api/queue-resume" : "/api/queue-pause",
              scopeBody,
            )
          }
        >
          {" "}
          {job.scope_paused ? "Resume" : "Pause"} scope
        </Menu.Item>
      </Menu.Dropdown>
    </Menu>
  );
}
function resolve(w: any, item: Row, target: string) {
  w.edit({
    title: "Resolve external outcome",
    initial: {
      action: "dismiss",
      reason: "",
      message_id: 0,
      sent_at: "",
      result: "",
      ack: false,
    },
    fields: [
      {
        name: "action",
        label: "Resolution",
        type: "select",
        options: [
          { value: "dismiss", label: "Close without confirming success" },
          { value: "confirm", label: "Confirm success" },
        ],
      },
      { name: "reason", label: "Reason", type: "area", required: true },
      ...(target.startsWith("delivery:")
        ? [
            {
              name: "message_id",
              label: "Telegram message ID (for confirmed delivery)",
              type: "number",
            },
            { name: "sent_at", label: "Send time, ISO format with timezone" },
          ]
        : [{ name: "result", label: "Confirmed result (JSON)", type: "area" }]),
      { name: "ack", label: "I checked the external outcome", type: "boolean" },
    ],
    save: async (v: Row) => {
      if (!v.ack) throw Error("Check the external outcome first.");
      const body: Row = {
        job_id: item.job_id,
        target,
        version: item.version,
        action: v.action,
        reason: v.reason,
      };
      if (v.action === "confirm") {
        if (target.startsWith("delivery:")) {
          body.message_id = Number(v.message_id);
          body.sent_at = Date.parse(v.sent_at);
          if (body.message_id <= 0 || !Number.isFinite(body.sent_at))
            throw Error("Enter a valid message ID and send time.");
        } else {
          JSON.parse(v.result);
          body.result = v.result;
        }
      }
      return api("/api/resolve-outcome", "POST", body);
    },
  });
}
export function DeliveryActions({ item }: { item: Row }) {
  const w = useWorkspace();
  return (
    <Group gap="xs">
      {!item.resolution && ["sending", "uncertain"].includes(item.state) && (
        <Button
          size="xs"
          variant="subtle"
          onClick={() => resolve(w, item, "delivery:" + item.part)}
        >
          Resolve
        </Button>
      )}
      {item.message_id && item.state === "sent" ? (
        <Menu>
          <Menu.Target>
            <Button size="xs" variant="subtle">
              Message actions
            </Button>
          </Menu.Target>
          <Menu.Dropdown>
            <Menu.Item
              onClick={() =>
                w.edit({
                  title: "Edit Telegram message",
                  initial: { text: item.text },
                  fields: [
                    {
                      name: "text",
                      label: "Message",
                      type: "area",
                      required: true,
                    },
                  ],
                  save: (v: Row) =>
                    api("/api/message-action", "POST", {
                      ...scope(item),
                      message_id: item.message_id,
                      action: "edit",
                      text: v.text,
                    }),
                })
              }
            >
              Edit
            </Menu.Item>
            <Menu.Item
              color="red"
              onClick={() =>
                w.confirm(
                  "Delete Telegram message",
                  "/api/message-action",
                  {
                    ...scope(item),
                    message_id: item.message_id,
                    action: "delete",
                    text: "",
                  },
                  "POST",
                  "The message will be removed from Telegram for everyone.",
                )
              }
            >
              Delete
            </Menu.Item>
          </Menu.Dropdown>
        </Menu>
      ) : null}
    </Group>
  );
}
function Records({ kind }: { kind: string }) {
  const w = useWorkspace();
  const [search, setSearch] = useRemember(kind + "/search", ""),
    [status, setStatus] = useRemember(kind + "/status", ""),
    [jobKind, setKind] = useRemember("jobs/kind", "");
  const q = useList(kind, {
    q: search,
    status,
    job_kind: kind === "jobs" ? jobKind : "",
  });
  const states =
    kind === "jobs"
      ? ["pending", "leased", "retry", "completed", "dead"]
      : kind === "deliveries"
        ? ["sent", "sending", "uncertain"]
        : kind === "tools"
          ? ["started", "completed", "uncertain"]
          : ["completed", "failed"];
  let columns;
  if (kind === "jobs")
    columns = [
      {
        label: "Job",
        render: (r: Row) => (
          <Button variant="subtle" onClick={() => w.job(r.id)}>
            #{r.id} · {jobKinds[r.kind] || r.kind}
          </Button>
        ),
      },
      { label: "Conversation", render: (r: Row) => w.scopeLabel(r) },
      {
        label: "Execution",
        render: (r: Row) => (
          <Stack gap={4}>
            <Badge>{r.status}</Badge>
            <Text size="sm">
              {r.attempts}/{r.max_attempts} attempts · {r.phase}
            </Text>
            {r.failure_class && <Text c="dimmed">{failureLabel(r)}</Text>}
          </Stack>
        ),
      },
      { label: "Updated", render: (r: Row) => time(r.updated_at) },
      { label: "Actions", render: (r: Row) => <JobActions job={r} /> },
    ];
  else if (kind === "deliveries")
    columns = [
      { label: "Conversation", render: (r: Row) => w.scopeLabel(r) },
      {
        label: "Message",
        render: (r: Row) => (
          <>
            <div className="copy">{r.text}</div>
            <Button variant="subtle" onClick={() => w.job(r.job_id)}>
              Job {r.job_id}
            </Button>
          </>
        ),
      },
      {
        label: "Delivery",
        render: (r: Row) => (
          <>
            <Badge>{r.resolution || r.state}</Badge>
            <DeliveryActions item={r} />
          </>
        ),
      },
    ];
  else if (kind === "tools")
    columns = [
      {
        label: "Job",
        render: (r: Row) => (
          <>
            <Button variant="subtle" onClick={() => w.job(r.job_id)}>
              Job {r.job_id}
            </Button>
            <Text size="sm">{w.scopeLabel(r)}</Text>
          </>
        ),
      },
      {
        label: "Request / result",
        render: (r: Row) => (
          <>
            <Details label="Request" value={r.request} />
            <Details label="Result" value={r.result} />
          </>
        ),
      },
      {
        label: "State",
        render: (r: Row) => (
          <>
            <Badge>{r.resolution || r.state}</Badge>
            {r.state === "uncertain" && !r.resolution && (
              <Button variant="subtle" onClick={() => resolve(w, r, r.step)}>
                Resolve
              </Button>
            )}
          </>
        ),
      },
    ];
  else
    columns = [
      {
        label: "Action",
        render: (r: Row) => (
          <>
            <Text>{model.auditLabel(r.operation)}</Text>
            <Text size="xs" c="dimmed">
              {r.operation}
            </Text>
            <Badge color={r.status >= 400 ? "red" : "green"}>
              {r.status >= 400 ? "Rejected / failed" : "Successful"}
            </Badge>
          </>
        ),
      },
      {
        label: "Actor / time",
        render: (r: Row) => (
          <>
            {r.subject}
            <Text size="sm">{time(r.created_at)}</Text>
          </>
        ),
      },
      {
        label: "Changes",
        render: (r: Row) => (
          <>
            <Details label="Request" value={r.request} />
            <Details label="Before" value={r.before_state} />
            <Details label="After" value={r.after_state} />
          </>
        ),
      },
    ];
  return (
    <Stack>
      <Group grow className="filters">
        <TextInput
          label="Search"
          value={search}
          onChange={(e) => setSearch(e.currentTarget.value)}
        />
        <Select
          label="Status"
          value={status}
          onChange={(v) => setStatus(v || "")}
          data={[
            { value: "", label: "All statuses" },
            ...states.map((value) => ({ value, label: pretty(value) })),
          ]}
        />
        {kind === "jobs" && (
          <Select
            label="Kind"
            value={jobKind}
            onChange={(v) => setKind(v || "")}
            data={[
              { value: "", label: "All kinds" },
              ...Object.entries(jobKinds).map(([value, label]) => ({
                value,
                label: String(label),
              })),
            ]}
          />
        )}
      </Group>
      <QueryStatus query={q} />
      <DataTable rows={q.items} columns={columns} />
      {q.pager}
      {kind === "jobs" && <Backlog />}
    </Stack>
  );
}
function Backlog() {
  const w = useWorkspace(),
    q = useAPI("/api/queue/backlog");
  return (
    <Stack>
      <Title order={3}>Queue by conversation</Title>
      <QueryStatus query={q} />
      <DataTable
        rows={q.data || []}
        columns={[
          { label: "Conversation", render: (r) => w.scopeLabel(r) },
          {
            label: "Work",
            render: (r) => (
              <Text>
                Pending {r.pending || 0} · Leased {r.leased || 0} · Retry{" "}
                {r.retry || 0} · {r.active_phase}
              </Text>
            ),
          },
          {
            label: "Actions",
            render: (r) => (
              <Group>
                <Button
                  variant="default"
                  onClick={() =>
                    w.confirm(
                      r.scope_paused ? "Resume scope" : "Pause scope",
                      r.scope_paused ? "/api/queue-resume" : "/api/queue-pause",
                      {
                        agent_id: r.agent_id,
                        bot_id: r.bot_id,
                        chat_id: r.chat_id,
                      },
                    )
                  }
                >
                  {r.scope_paused ? "Resume" : "Pause"}
                </Button>
                <Button
                  color="red"
                  variant="subtle"
                  onClick={() =>
                    w.confirm(
                      "Cancel all pending jobs",
                      "/api/queue-cancel-bulk",
                      {
                        agent_id: r.agent_id,
                        bot_id: r.bot_id,
                        chat_id: r.chat_id,
                      },
                      "POST",
                      "All pending and retry jobs in this scope will be cancelled.",
                    )
                  }
                >
                  Cancel pending
                </Button>
              </Group>
            ),
          },
        ]}
      />
    </Stack>
  );
}
// birthdate formats the optional Telegram birthdate as DD.MM or DD.MM.YYYY.
const birthdate = (r: Row) => {
  if (!r.birth_day || !r.birth_month) return "";
  const pad = (n: number) => String(n).padStart(2, "0");
  const date = pad(r.birth_day) + "." + pad(r.birth_month);
  return r.birth_year ? date + "." + r.birth_year : date;
};
export function People({ profiles = false }: { profiles?: boolean }) {
  const w = useWorkspace();
  const [q, setQ] = useRemember("people-search", ""),
    [type, setType] = useRemember("people-type", ""),
    [person, setPerson] = useRemember<Row | null>("profile", null);
  const list = useList("users", { q, actor_type: type });
  const facts = useAPI(
    profiles && person
      ? "/api/user-profile?" +
          qs({ agent_id: person.agent_id, user_id: person.user_id })
      : null,
  );
  return (
    <Stack>
      <Group grow className="filters">
        <TextInput
          label="Search people"
          value={q}
          onChange={(e) => setQ(e.currentTarget.value)}
        />
        <Select
          label="People / bots"
          value={type}
          onChange={(v) => setType(v || "")}
          data={[
            { value: "", label: "Everyone" },
            { value: "human", label: "People" },
            { value: "bot", label: "Bots" },
          ]}
        />
      </Group>
      <QueryStatus query={list} />
      <DataTable
        rows={list.items}
        columns={[
          {
            label: "Person",
            render: (r) => (
              <>
                <Text>{r.name || r.username || r.user_id}</Text>
                <Text size="sm" c="dimmed">
                  {r.agent_id} · {r.user_id}
                  {r.is_bot ? " · bot" : ""}
                  {birthdate(r) ? " · birthday " + birthdate(r) : ""}
                </Text>
              </>
            ),
          },
          profiles
            ? {
                label: "Memory",
                render: (r) => (
                  <Button variant="light" onClick={() => setPerson(r)}>
                    Remembered facts
                  </Button>
                ),
              }
            : {
                label: "Access",
                render: (r) => (
                  <Group>
                    <Badge>{r.blocked ? "Blocked" : "Allowed"}</Badge>
                    <Button
                      variant="default"
                      onClick={() =>
                        w.edit({
                          title: "Change role",
                          initial: { role: r.role },
                          fields: [
                            {
                              name: "role",
                              label: "Role",
                              type: "select",
                              options: [
                                {
                                  value: "reader",
                                  label: "Reader — replies only",
                                },
                                {
                                  value: "user",
                                  label: "User — replies and allowed tools",
                                },
                              ],
                            },
                          ],
                          save: (v: Row) =>
                            api("/api/user-role", "POST", {
                              agent_id: r.agent_id,
                              user_id: r.user_id,
                              role: v.role,
                              version: r.version,
                            }),
                        })
                      }
                    >
                      {r.role}
                    </Button>
                    <Button
                      variant="subtle"
                      color={r.blocked ? "blue" : "red"}
                      onClick={() =>
                        w.confirm(
                          r.blocked ? "Unblock person" : "Block person",
                          "/api/user-block",
                          {
                            agent_id: r.agent_id,
                            user_id: r.user_id,
                            blocked: !r.blocked,
                          },
                          "POST",
                          "Applies across all bots and chats. Blocking pauses tasks and retires queued work.",
                        )
                      }
                    >
                      {r.blocked ? "Unblock" : "Block"}
                    </Button>
                  </Group>
                ),
              },
        ]}
      />
      {list.pager}
      {profiles && person && (
        <>
          <Title order={3}>
            {person.name || person.user_id} · Remembered facts
          </Title>
          <QueryStatus query={facts} />
          {(facts.data || []).map((m: Row) => (
            <Paper
              withBorder
              p="md"
              key={[m.bot_id, m.chat_id, m.source_message_id].join("/")}
            >
              <div className="copy">{m.content}</div>
              <Text size="sm" c="dimmed">
                {m.chat_title || m.chat_id} · {time(m.created_at)}
              </Text>
              <Group>
                <Button
                  variant="subtle"
                  onClick={() => w.source(m, m.source_message_id)}
                >
                  Source message
                </Button>
                <Button
                  variant="subtle"
                  color="red"
                  onClick={() =>
                    w.confirm(
                      "Forget fact",
                      "/api/memory",
                      { ...scope(m), source_message_id: m.source_message_id },
                      "DELETE",
                      "Removes the fact from memory; the original message remains.",
                    )
                  }
                >
                  Forget
                </Button>
              </Group>
            </Paper>
          ))}
          {facts.data?.length === 0 && (
            <Text c="dimmed">No remembered facts.</Text>
          )}
        </>
      )}
    </Stack>
  );
}
const settingHints: Row = {
  agent_id:
    "Identifies the agent whose bots and conversations this process serves.",
  log_level:
    "Logging detail: debug, info, warn or error. Debug increases log volume.",
  "limits.active_tasks_per_user":
    "Maximum active scheduled tasks owned by one user; 0 disables the limit.",
  "limits.compaction_session_chars":
    "Character budget for the short-term memory summary.",
  "limits.compaction_session_threshold":
    "New messages required before updating the short-term summary.",
};
const settingHint = (name: string) =>
  settingHints[name] ||
  (name === "limits.compaction_min_messages"
    ? "Minimum new messages required before compaction."
    : name.includes("timeout")
      ? "Maximum wait before the operation fails."
      : name.includes("bytes")
        ? "Maximum allowed size in bytes."
        : name.includes("concurrency")
          ? "Maximum number of simultaneous operations."
          : name.includes("model")
            ? "Model identifier used by the configured provider."
            : name.includes("endpoint")
              ? "Service endpoint URL."
              : name.includes("interval") ||
                  name.includes("window") ||
                  name.includes("poll") ||
                  name.includes("lease")
                ? "Duration such as 30s, 5m or 1h."
                : name.includes("quota") || name.includes("calls_per")
                  ? "Usage limit; 0 disables the limit."
                  : name.includes("rounds") ||
                      name.includes("messages") ||
                      name.includes("tokens")
                    ? "Maximum count for one operation."
                    : "Inherited unless overridden in this scope. Changes apply to running replicas; consult the configuration reference for this advanced field.");

function Settings() {
  const w = useWorkspace();
  const [selected, setScope] = useRemember("settings/scope", "shared"),
    [search, setSearch] = useRemember("settings/search", "");
  const q = useAPI("/api/settings?scope=" + selected),
    runtime = useAPI("/api/runtime");
  const groups = new Map<string, Row[]>();
  for (const r of q.data || []) {
    if (
      r.name === "mcp.servers" ||
      !`${r.name} ${settingHint(r.name)}`
        .toLowerCase()
        .includes(search.toLowerCase())
    )
      continue;
    const key = r.name.split(".")[0];
    if (!groups.has(key)) groups.set(key, []);
    groups.get(key)!.push(r);
  }
  return (
    <Stack>
      <Group grow className="filters">
        <Select
          label="Scope"
          value={selected}
          onChange={(v) => setScope(v || "shared")}
          data={[
            { value: "shared", label: "Shared" },
            { value: "api", label: "API" },
            { value: "worker", label: "Worker" },
          ]}
        />
        <TextInput
          label="Find setting"
          value={search}
          onChange={(e) => setSearch(e.currentTarget.value)}
        />
      </Group>
      <QueryStatus query={q} />
      <Text>
        Runtime: {runtime.data?.state || "loading"} {runtime.data?.error}
      </Text>
      {[...groups].map(([group, items]) => (
        <Paper withBorder p="md" key={group}>
          <details open={search ? true : undefined}>
            <summary>
              {pretty(group)} · {items.length} settings
            </summary>
            <Stack>
              {items.map((r) => (
                <Paper key={r.name} p="sm">
                  <Text fw={600}>{pretty(r.name)}</Text>
                  <Text size="sm" c="dimmed">
                    {settingHint(r.name)}
                  </Text>
                  <Text size="sm" c="dimmed">
                    {r.secret
                      ? "Protected value"
                      : `Effective: ${r.effective_value || "—"}`}{" "}
                    · {r.source}
                  </Text>
                  <Group>
                    <Button
                      variant="light"
                      onClick={() =>
                        w.edit({
                          title: r.name,
                          initial: { value: r.secret ? "" : r.effective_value },
                          fields: [
                            {
                              name: "value",
                              label: "New value",
                              type: r.secret ? "password" : "text",
                              description: r.secret
                                ? "Enter a replacement secret."
                                : "Overrides this scope. Changes apply automatically.",
                            },
                          ],
                          save: (v: Row) =>
                            api("/api/settings", "POST", {
                              scope: r.scope,
                              name: r.name,
                              value: v.value,
                              version: r.version,
                            }),
                        })
                      }
                    >
                      Edit
                    </Button>
                    {r.overridden && (
                      <Button
                        variant="subtle"
                        onClick={() =>
                          w.confirm(
                            "Reset override",
                            "/api/settings",
                            {
                              scope: r.scope,
                              name: r.name,
                              version: r.version,
                            },
                            "DELETE",
                            "The inherited configuration will apply again.",
                          )
                        }
                      >
                        Reset
                      </Button>
                    )}
                  </Group>
                </Paper>
              ))}
            </Stack>
          </details>
        </Paper>
      ))}
    </Stack>
  );
}
export function SystemPages() {
  const w = useWorkspace(),
    route = w.route;
  const names: Row = {
    status: "Overview",
    settings: "Runtime settings",
    people: "Users & access",
    capabilities: "Components",
    jobs: "Jobs",
    outgoing: "Deliveries",
    outcomes: "Tool calls",
    audit: "Audit log",
  };
  const data = w.status || {},
    a = data.activity || {};
  const [older, setOlder] = useRemember("overview/older", false);
  const failed = model.failureGroups(a.recent_failures || []);
  const visible = older
    ? failed
    : failed
        .filter((g: any) => Date.now() - Number(g.latest.updated_at) < 86400000)
        .slice(0, 3);
  return (
    <Stack>
      <PageTitle title={names[route] || route} />
      {route === "settings" ? (
        <Settings />
      ) : route === "people" ? (
        <People />
      ) : route === "capabilities" ? (
        <>
          <Text c="dimmed">
            Configuration inventory; this is not a live external connectivity
            test.
          </Text>
          <DataTable
            rows={data.capabilities || []}
            columns={[
              { label: "Component", render: (r) => r.name },
              { label: "Configuration", render: (r) => r.detail },
              {
                label: "State",
                render: (r) => (
                  <Badge>
                    {(
                      {
                        ready: "Configured",
                        conditional: "Conditional",
                        off: "Disabled",
                      } as Row
                    )[r.state] || r.state}
                  </Badge>
                ),
              },
            ]}
          />
        </>
      ) : route === "status" ? (
        <>
          <Alert color={data.database === "ready" ? "green" : "blue"}>
            Database {data.database} · Started {time(data.runtime?.started_at)}{" "}
            · {data.revision}
          </Alert>
          <SimpleGrid cols={{ base: 2, sm: 4 }}>
            {[
              ["Bots", a.bots],
              ["Conversations", a.chats],
              ["People", a.users],
              ["Messages", a.messages],
              ["Remembered facts", a.remembered_facts],
              ["Active tasks", a.active_tasks],
              ["Uncertain sends", a.uncertain_deliveries],
              ["Uncertain tools", a.uncertain_tools],
            ].map(([label, value]) => (
              <Paper key={label} p="md" withBorder>
                <Text size="xl" fw={700}>
                  {value || 0}
                </Text>
                <Text c="dimmed">{label}</Text>
              </Paper>
            ))}
          </SimpleGrid>
          <Text>Last activity: {time(a.last_activity_at)}</Text>
          <Group>
            {(a.queue || []).map((q: Row) => (
              <Badge key={q.status}>
                {q.status}: {q.count}
              </Badge>
            ))}
          </Group>
          <Title order={3}>Recent failed work</Title>
          <Text size="sm" c="dimmed">
            Historical failures, not necessarily a current outage. Up to ten
            recent failures.
          </Text>
          <Button variant="subtle" onClick={() => setOlder(!older)}>
            {older ? "Show last 24 hours" : "Show older failures"}
          </Button>
          <DataTable
            rows={visible.map((g: any) => ({
              ...g.latest,
              occurrences: g.items,
            }))}
            columns={[
              {
                label: "Failure",
                render: (r) => (
                  <>
                    <Button variant="subtle" onClick={() => w.job(r.id)}>
                      {failureLabel(r)} · #{r.id}
                    </Button>
                    {r.occurrences.length > 1 && (
                      <details>
                        <summary>{r.occurrences.length} occurrences</summary>
                        {r.occurrences.map((j: Row) => (
                          <Button
                            key={j.id}
                            variant="subtle"
                            onClick={() => w.job(j.id)}
                          >
                            #{j.id} · {time(j.updated_at)}
                          </Button>
                        ))}
                      </details>
                    )}
                  </>
                ),
              },
              { label: "Context", render: (r) => w.scopeLabel(r) },
              { label: "Time", render: (r) => time(r.updated_at) },
            ]}
          />
        </>
      ) : (
        <Records
          kind={
            route === "outgoing"
              ? "deliveries"
              : route === "outcomes"
                ? "tools"
                : route
          }
        />
      )}
    </Stack>
  );
}
