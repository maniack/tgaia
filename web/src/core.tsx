import {
  createContext,
  useContext,
  useState,
  useCallback,
  useSyncExternalStore,
  useEffect,
  useRef,
  type ReactNode,
} from "react";
import { useQuery, QueryClient } from "@tanstack/react-query";
import {
  Alert,
  Button,
  Group,
  Loader,
  Modal,
  NumberInput,
  Select,
  Stack,
  Switch,
  Textarea,
  TextInput,
  Text,
  Table,
  Paper,
  Title,
} from "@mantine/core";
export type Row = Record<string, any>;
export type Scope = {
  agent_id: string;
  bot_id: number;
  chat_id: number;
  thread_id?: number;
};
export const scope = (s: Row): Scope => ({
  agent_id: s.agent_id,
  bot_id: Number(s.bot_id),
  chat_id: Number(s.chat_id || 0),
  thread_id: Number(s.thread_id || 0),
});
export const scopeKey = (s: Row) =>
  JSON.stringify([
    s.agent_id,
    String(s.bot_id),
    String(s.chat_id || 0),
    String(s.thread_id || 0),
  ]);
export const chatKey = (s: Row) =>
  JSON.stringify([s.agent_id, String(s.chat_id), String(s.thread_id || 0)]);
export const qs = (value: Row) =>
  new URLSearchParams(
    Object.entries(value)
      .filter(([, v]) => v !== undefined && v !== null)
      .map(([k, v]) => [k, String(v)]),
  ).toString();
export const time = (v: any) => {
  if (!v) return "—";
  const parsed = new Date(
    typeof v === "string" && !/^\d+$/.test(v) ? v : Number(v),
  );
  return Number.isNaN(parsed.getTime()) ? "—" : parsed.toLocaleString();
};
export const client = new QueryClient({
  defaultOptions: {
    queries: { staleTime: 5000, retry: 1, refetchOnWindowFocus: true },
    mutations: { retry: false },
  },
});
let csrf = "";
export async function api<T = any>(
  path: string,
  method = "GET",
  body?: unknown,
  signal?: AbortSignal,
): Promise<T> {
  const response = await fetch(path, {
    method,
    signal: signal
      ? AbortSignal.any([signal, AbortSignal.timeout(30000)])
      : AbortSignal.timeout(30000),
    headers: { "Content-Type": "application/json", "X-CSRF-Token": csrf },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  if (response.status === 401) {
    location.assign("/login");
    throw Error("Session expired. Sign in again.");
  }
  const raw = await response.text();
  if (!response.ok) {
    const safe =
      raw.length < 500 && !raw.includes("<") ? raw : "Request failed";
    throw Error(
      `${safe} (${response.status})${response.headers.get("X-Request-ID") ? " · Request " + response.headers.get("X-Request-ID") : ""}`,
    );
  }
  const result = raw ? JSON.parse(raw) : null;
  if (path === "/api/state") csrf = result.csrf;
  return result;
}
export function useAPI<T = any>(path: string | null, poll = true) {
  return useQuery<T>({
    queryKey: [path],
    queryFn: ({ signal }) => api(path!, "GET", undefined, signal),
    enabled: !!path,
    refetchInterval: poll ? 8000 : false,
  });
}
const remembered = new Map<string, any>();
const listeners = new Map<string, Set<() => void>>();
export function useRemember<T>(key: string, initial: T) {
  if (!remembered.has(key)) remembered.set(key, initial);
  const subscribe = useCallback(
    (listener: () => void) => {
      if (!listeners.has(key)) listeners.set(key, new Set());
      listeners.get(key)!.add(listener);
      return () => {
        listeners.get(key)?.delete(listener);
      };
    },
    [key],
  );
  const value = useSyncExternalStore(subscribe, () => remembered.get(key)) as T;
  const setValue = (next: T | ((previous: T) => T)) => {
    const previous = remembered.get(key);
    const value =
      typeof next === "function" ? (next as (p: T) => T)(previous) : next;
    if (Object.is(previous, value)) return;
    remembered.set(key, value);
    listeners.get(key)?.forEach((listener) => listener());
  };
  return [value, setValue] as const;
}
export async function allPages(kind: string, signal: AbortSignal) {
  const items: Row[] = [];
  let cursor = "";
  do {
    const page = await api(
      "/api/lists/" + kind + "?" + qs({ limit: 100, cursor }),
      "GET",
      undefined,
      signal,
    );
    items.push(...page.items);
    cursor = page.next_cursor || "";
  } while (cursor);
  return items;
}
export function useList(kind: string, filter: Row = {}) {
  const signature = qs(filter);
  const [pages, setPages] = useRemember<string[]>(
    "page/" + kind + "/" + signature,
    [""],
  );
  const cursor = pages.at(-1) || "";
  const query = useAPI(
    "/api/lists/" + kind + "?" + qs({ ...filter, limit: 50, cursor }),
  );
  return {
    ...query,
    items: (query.data?.items || []) as Row[],
    pager: (
      <Group>
        <Button
          variant="default"
          disabled={pages.length === 1 || query.isFetching}
          onClick={() => setPages((p) => p.slice(0, -1))}
        >
          Previous
        </Button>
        <Text size="sm">Page {pages.length}</Text>
        <Button
          variant="default"
          disabled={!query.data?.next_cursor || query.isFetching}
          onClick={() => setPages((p) => [...p, query.data.next_cursor])}
        >
          Next
        </Button>
      </Group>
    ),
  };
}
export const Workspace = createContext<any>(null);
export const useWorkspace = () => useContext(Workspace);
export function botLabel(b: Row) {
  const name = b.bot_name || b.name,
    username = b.bot_username || b.username;
  return (
    [name, username ? "@" + String(username).replace(/^@/, "") : ""]
      .filter(Boolean)
      .join(" · ") || `Bot ${b.bot_id}`
  );
}
export function ScopeSelect({ botOnly = false }: { botOnly?: boolean }) {
  const w = useWorkspace();
  const items = botOnly ? w.bots : w.chats;
  return (
    <Select
      searchable
      label={botOnly ? "Bot" : "Conversation"}
      data={items.map((s: Row) => ({
        value: botOnly ? `${s.agent_id}/${s.bot_id}` : scopeKey(s),
        label: botOnly
          ? botLabel(s)
          : `${s.title || s.chat_id} · ${botLabel(s)}${s.thread_id ? " · Topic " + s.thread_id : ""}`,
      }))}
      value={botOnly ? w.bot : w.selected ? scopeKey(w.selected) : null}
      onChange={(v) =>
        botOnly
          ? w.selectBot(v)
          : w.setSelected(items.find((s: Row) => scopeKey(s) === v))
      }
      allowDeselect={false}
    />
  );
}
export function QueryStatus({ query }: { query: any }) {
  return query.error ? (
    <Alert color="red" title="Could not update">
      <Text>{query.error.message}</Text>
      <Button variant="subtle" onClick={() => query.refetch()}>
        Retry
      </Button>
    </Alert>
  ) : query.isPending ? (
    <Loader size="sm" />
  ) : null;
}
export function Details({ label, value }: { label: string; value: any }) {
  let text = value;
  if (typeof value !== "string") text = JSON.stringify(value, null, 2);
  else
    try {
      text = JSON.stringify(JSON.parse(value), null, 2);
    } catch {}
  return (
    <details>
      <summary>{label}</summary>
      <pre className="copy">{text || "None recorded."}</pre>
    </details>
  );
}
export function DataTable({
  rows,
  columns,
  empty = "No matching records.",
}: {
  rows: Row[];
  columns: { label: string; render: (r: Row) => ReactNode }[];
  empty?: string;
}) {
  if (!rows.length)
    return (
      <Paper withBorder p="lg">
        <Text c="dimmed">{empty}</Text>
      </Paper>
    );
  return (
    <Table className="records" verticalSpacing="md" highlightOnHover>
      <Table.Thead>
        <Table.Tr>
          {columns.map((c) => (
            <Table.Th key={c.label}>{c.label}</Table.Th>
          ))}
        </Table.Tr>
      </Table.Thead>
      <Table.Tbody>
        {rows.map((r, i) => (
          <Table.Tr
            key={
              r.id ||
              [
                r.agent_id,
                r.bot_id,
                r.chat_id,
                r.user_id,
                r.job_id,
                r.step,
                r.part,
                r.name,
              ].join("/") ||
              i
            }
          >
            {columns.map((c) => (
              <Table.Td key={c.label} data-label={c.label}>
                {c.render(r)}
              </Table.Td>
            ))}
          </Table.Tr>
        ))}
      </Table.Tbody>
    </Table>
  );
}
export type Field = {
  name: string;
  label: string;
  type?:
    | "text"
    | "area"
    | "number"
    | "boolean"
    | "select"
    | "password"
    | "datetime-local";
  options?: { value: string; label: string }[];
  description?: string;
  required?: boolean;
};
export type Editor = {
  title: string;
  initial: Row;
  fields: Field[];
  save: (v: Row) => Promise<unknown>;
  confirm?: string;
  actionLabel?: string;
};
export function EditorModal({
  editor,
  close,
}: {
  editor: Editor | null;
  close: () => void;
}) {
  const dirty = useRef(false);
  const [discard, setDiscard] = useState(false);
  const requestClose = () => (dirty.current ? setDiscard(true) : close());
  useEffect(() => {
    dirty.current = false;
    setDiscard(false);
  }, [editor]);
  return (
    <Modal
      opened={!!editor}
      onClose={requestClose}
      title={editor?.title}
      size="lg"
    >
      {editor && (
        <EditorForm
          editor={editor}
          close={close}
          cancel={requestClose}
          onDirty={(v) => {
            dirty.current = v;
          }}
        />
      )}
      {discard && (
        <Alert color="orange" mt="md" title="Discard unsaved changes?">
          <Group mt="sm">
            <Button variant="default" onClick={() => setDiscard(false)}>
              Keep editing
            </Button>
            <Button color="red" onClick={close}>
              Discard changes
            </Button>
          </Group>
        </Alert>
      )}
    </Modal>
  );
}
function EditorForm({
  editor,
  close,
  cancel,
  onDirty,
}: {
  editor: Editor;
  close: () => void;
  cancel: () => void;
  onDirty: (v: boolean) => void;
}) {
  const [initial] = useState(editor.initial);
  const [values, set] = useState(initial),
    [pending, busy] = useState(false),
    [error, fail] = useState("");
  const dirty = JSON.stringify(values) !== JSON.stringify(initial);
  useEffect(() => {
    onDirty(dirty);
  });
  useEffect(() => {
    if (!dirty) return;
    const protect = (e: BeforeUnloadEvent) => {
      e.preventDefault();
      e.returnValue = "";
    };
    window.addEventListener("beforeunload", protect);
    return () => window.removeEventListener("beforeunload", protect);
  }, [dirty]);
  return (
    <form
      onSubmit={async (e) => {
        e.preventDefault();
        busy(true);
        fail("");
        try {
          await editor.save(values);
          await client.invalidateQueries();
          close();
        } catch (e) {
          fail(String(e));
        } finally {
          busy(false);
        }
      }}
    >
      <Stack>
        {editor.confirm && <Alert color="orange">{editor.confirm}</Alert>}
        {editor.fields.map((f) => {
          const common = {
            label: f.label,
            description: f.description,
            required: f.required,
          };
          const value = values[f.name];
          const put = (v: any) => set((p) => ({ ...p, [f.name]: v }));
          return f.type === "boolean" ? (
            <Switch
              key={f.name}
              {...common}
              checked={!!value}
              onChange={(e) => put(e.currentTarget.checked)}
            />
          ) : f.type === "number" ? (
            <NumberInput
              key={f.name}
              {...common}
              value={value ?? 0}
              onChange={put}
            />
          ) : f.type === "select" ? (
            <Select
              key={f.name}
              {...common}
              data={f.options || []}
              value={String(value ?? "")}
              onChange={put}
            />
          ) : f.type === "area" ? (
            <Textarea
              key={f.name}
              {...common}
              autosize
              minRows={4}
              maxRows={18}
              value={value || ""}
              onChange={(e) => put(e.currentTarget.value)}
            />
          ) : (
            <TextInput
              key={f.name}
              {...common}
              type={f.type || "text"}
              value={value ?? ""}
              onChange={(e) => put(e.currentTarget.value)}
            />
          );
        })}
        {error && <Alert color="red">{error}</Alert>}
        <Group justify="flex-end">
          <Button variant="default" onClick={cancel} disabled={pending}>
            Cancel
          </Button>
          <Button type="submit" loading={pending}>
            {editor.actionLabel || "Save"}
          </Button>
        </Group>
      </Stack>
    </form>
  );
}
export function PageTitle({
  title,
  description,
  children,
}: {
  title: string;
  description?: string;
  children?: ReactNode;
}) {
  return (
    <Group justify="space-between" align="start">
      <div>
        <Title order={2}>{title}</Title>
        {description && <Text c="dimmed">{description}</Text>}
      </div>
      {children}
    </Group>
  );
}
