import { it, expect, vi } from "vitest";
import {
  render,
  screen,
  waitFor,
  act,
  fireEvent,
} from "@testing-library/react";
import { MantineProvider } from "@mantine/core";
import { QueryClientProvider } from "@tanstack/react-query";
import App from "./App";
import { client } from "./core";

it("renders every workspace route with API data without runtime errors", async () => {
  const chat = { agent_id: "main", bot_id: 1, chat_id: 10, title: "Test chat" };
  vi.stubGlobal(
    "fetch",
    vi.fn(async (path: string) => {
      const url = new URL(path, "http://localhost");
      let body: any = [];
      if (url.pathname === "/api/state")
        body = { csrf: "test", mock_telegram: true };
      else if (url.pathname === "/api/status")
        body = {
          database: "ready",
          activity: {},
          runtime: { bot_profiles: [] },
          capabilities: [],
        };
      else if (url.pathname.startsWith("/api/lists/"))
        body = {
          items: url.pathname.endsWith("/chats")
            ? [chat]
            : url.pathname.endsWith("/bots")
              ? [{ agent_id: "main", bot_id: 1, name: "Test bot" }]
              : [],
          next_cursor: "",
        };
      else if (url.pathname === "/api/vfs")
        body = url.searchParams.has("path")
          ? { file: { content: "File content from selected bot", version: 1 } }
          : { files: [{ path: "/report.txt" }] };
      else if (url.pathname === "/api/context")
        body = { Memory: [], ExplicitMemories: [] };
      else if (url.pathname === "/api/mcp")
        body = { servers: [], bots: [], scope: "shared", version: 0 };
      else if (url.pathname === "/api/runtime") body = { state: "ready" };
      return new Response(JSON.stringify(body));
    }),
  );
  const errors = vi.spyOn(console, "error").mockImplementation(() => {});
  render(
    <MantineProvider>
      <QueryClientProvider client={client}>
        <App />
      </QueryClientProvider>
    </MantineProvider>,
  );
  await screen.findByText("Local preview");
  for (const route of [
    "status",
    "conversations",
    "chat-settings",
    "tasks",
    "instructions",
    "behaviour",
    "knowledge",
    "profiles",
    "shared",
    "bot-profiles",
    "mcp",
    "skills",
    "files",
    "tool-limits",
    "settings",
    "people",
    "capabilities",
    "jobs",
    "outgoing",
    "outcomes",
    "audit",
  ]) {
    await act(async () => {
      window.location.hash = route;
      window.dispatchEvent(new HashChangeEvent("hashchange"));
    });
    await waitFor(() =>
      expect(document.querySelector("main h2")).not.toBeNull(),
    );
  }
  await act(async () => {
    window.location.hash = "files";
    window.dispatchEvent(new HashChangeEvent("hashchange"));
  });
  const root = await screen.findByRole("treeitem", { name: /Test bot/ });
  fireEvent.keyDown(root, { key: "Enter", code: "Enter" });
  fireEvent.keyDown(
    (await screen.findByText("Test chat", { exact: true })).closest(
      "[role=treeitem]",
    )!,
    { key: "Enter", code: "Enter" },
  );
  fireEvent.keyDown(
    (await screen.findByText("report.txt", { exact: true })).closest(
      "[role=treeitem]",
    )!,
    { key: "Enter", code: "Enter" },
  );
  await screen.findByText("File content from selected bot");
  expect(errors.mock.calls).toEqual([]);
  client.clear();
});
