import { useQuery } from "@tanstack/react-query";
import { Button, Group, Stack, Text, Select, Badge } from "@mantine/core";
import {
  api,
  allPages,
  DataTable,
  PageTitle,
  QueryStatus,
  scope,
  scopeKey,
  time,
  useList,
  useRemember,
  useWorkspace,
  type Row,
  type Field,
} from "./core";
export function Tasks() {
  const w = useWorkspace();
  const users = useQuery({
    queryKey: ["task-owners"],
    queryFn: ({ signal }) => allPages("users", signal),
  });
  const ownerName = (id: number) => {
    const person = users.data?.find((u) => u.user_id === id);
    return person
      ? `${person.name || person.username || "User"} · ${id}`
      : `User ${id}`;
  };
  const [filter, setFilter] = useRemember(
    "tasks/filter",
    w.selected ? scopeKey(w.selected) : "",
  );
  const selected = w.chats.find((c: Row) => scopeKey(c) === filter),
    q = useList("tasks", selected ? scope(selected) : {});
  const edit = (task?: Row) => {
    const s = task || selected || w.selected;
    const date = new Date(task?.run_at || Date.now() + 60000);
    const local = new Date(date.getTime() - date.getTimezoneOffset() * 60000)
      .toISOString()
      .slice(0, 16);
    w.edit({
      title: task ? "Edit task" : "New task",
      initial: {
        context: s ? scopeKey(s) : "",
        user_id: String(task?.user_id || ""),
        prompt: task?.prompt || "",
        at: local,
        minutes: (task?.interval_ms || 0) / 60000,
        active: task?.active ?? true,
      },
      fields: [
        {
          name: "context",
          label: "Conversation",
          type: "select",
          options: w.chats.map((c: Row) => ({
            value: scopeKey(c),
            label: w.scopeLabel(c),
          })),
          required: true,
        },
        {
          name: "user_id",
          label: "Owner",
          type: "select",
          options: [
            ...new Set([
              ...(users.data || []).map((u) => u.user_id),
              ...(task?.user_id ? [task.user_id] : []),
            ]),
          ].map((id) => ({ value: String(id), label: ownerName(id) })),
          required: true,
        },
        { name: "prompt", label: "Task prompt", type: "area", required: true },
        {
          name: "at",
          label: "Next run (local time)",
          type: "datetime-local",
          required: true,
        },
        {
          name: "minutes",
          label: "Repeat interval in minutes",
          type: "number",
          description: "0 runs once. 1440 repeats daily; 10080 weekly.",
        },
        { name: "active", label: "Enabled", type: "boolean" },
      ] as Field[],
      save: (v: Row) => {
        const chat = w.chats.find((c: Row) => scopeKey(c) === v.context) || s;
        if (!chat) throw Error("Choose a conversation.");
        if (!Number(v.user_id)) throw Error("Choose an owner.");
        return api("/api/tasks", "POST", {
          ...scope(chat),
          id: task?.id || "",
          version: task?.version || 0,
          user_id: Number(v.user_id),
          prompt: v.prompt,
          run_at: new Date(v.at).getTime(),
          interval_ms: Number(v.minutes) * 60000,
          active: v.active,
        });
      },
    });
  };
  return (
    <Stack>
      <PageTitle
        title="Scheduled tasks"
        description="Scheduled prompts, their owners and execution results."
      >
        <Button onClick={() => edit()}>New task</Button>
      </PageTitle>
      <Select
        searchable
        label="Conversation"
        value={filter}
        onChange={(v) => setFilter(v || "")}
        data={[
          { value: "", label: "All conversations" },
          ...w.chats.map((c: Row) => ({
            value: scopeKey(c),
            label: w.scopeLabel(c),
          })),
        ]}
      />
      <QueryStatus query={q} />
      <DataTable
        rows={q.items}
        columns={[
          {
            label: "Task",
            render: (r) => <div className="copy">{r.prompt}</div>,
          },
          {
            label: "Context",
            render: (r) => (
              <>
                {w.scopeLabel(r)}
                <Text size="sm">{ownerName(r.user_id)}</Text>
              </>
            ),
          },
          {
            label: "Schedule",
            render: (r) => (
              <>
                <Badge>{r.active ? "Enabled" : "Inactive"}</Badge>
                <Text>{r.active ? time(r.run_at) : "Not scheduled"}</Text>
                <Text size="sm">
                  {r.interval_ms
                    ? "Every " + r.interval_ms / 60000 + " minutes"
                    : "Once"}
                </Text>
              </>
            ),
          },
          {
            label: "Last execution",
            render: (r) =>
              r.last_job_id ? (
                <>
                  <Button variant="subtle" onClick={() => w.job(r.last_job_id)}>
                    {r.last_job_status}
                  </Button>
                  <Text size="sm">{time(r.last_job_at)}</Text>
                  <Text>{r.last_job_failure}</Text>
                </>
              ) : (
                <Text c="dimmed">No execution recorded.</Text>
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
                  color="red"
                  onClick={() =>
                    w.confirm(
                      "Delete scheduled task",
                      "/api/tasks",
                      { id: r.id, version: r.version },
                      "DELETE",
                      "The task and its future schedule will be removed.",
                    )
                  }
                >
                  Delete
                </Button>
              </Group>
            ),
          },
        ]}
      />
      {q.pager}
    </Stack>
  );
}
