import { describe, it, expect, vi } from "vitest";
import { render, screen, fireEvent, act } from "@testing-library/react";
import { MantineProvider } from "@mantine/core";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { useRemember, EditorModal, api, time } from "./core";
import { ReadingPane } from "./Conversations";

describe("state and data safety", () => {
  it("formats ISO runtime timestamps as well as database milliseconds", () => {
    expect(time("2026-12-01T10:00:00Z")).toBe(
      time(Date.parse("2026-12-01T10:00:00Z")),
    );
    expect(time("invalid")).toBe("—");
  });
  it("asks before discarding a changed form", () => {
    const close = vi.fn();
    render(
      <MantineProvider>
        <EditorModal
          editor={{
            title: "Edit",
            initial: { text: "original" },
            fields: [{ name: "text", label: "Text" }],
            save: vi.fn(),
          }}
          close={close}
        />
      </MantineProvider>,
    );
    fireEvent.change(screen.getByLabelText("Text"), {
      target: { value: "draft" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    expect(close).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button", { name: "Keep editing" }));
    expect((screen.getByLabelText("Text") as HTMLInputElement).value).toBe(
      "draft",
    );
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    fireEvent.click(screen.getByRole("button", { name: "Discard changes" }));
    expect(close).toHaveBeenCalledOnce();
  });
  it("isolates pagination by filter and restores the previous filter page", () => {
    function Probe({ filter }: { filter: string }) {
      const [page, setPage] = useRemember("test-page/" + filter, 1);
      return <button onClick={() => setPage((p) => p + 1)}>{page}</button>;
    }
    const r = render(<Probe filter="all" />);
    fireEvent.click(screen.getByRole("button"));
    expect(screen.getByRole("button").textContent).toBe("2");
    r.rerender(<Probe filter="failed" />);
    expect(screen.getByRole("button").textContent).toBe("1");
    r.rerender(<Probe filter="all" />);
    expect(screen.getByRole("button").textContent).toBe("2");
  });
  it("keeps form draft and optimistic concurrency version when background data changes", () => {
    const save = vi.fn();
    const editor = {
      title: "Edit",
      initial: { content: "original", version: 2 },
      fields: [{ name: "content", label: "Content", type: "area" as const }],
      save,
    };
    const Wrapper = ({ value }: { value: any }) => (
      <MantineProvider>
        <QueryClientProvider client={new QueryClient()}>
          <EditorModal editor={value} close={() => {}} />
        </QueryClientProvider>
      </MantineProvider>
    );
    const r = render(<Wrapper value={editor} />);
    fireEvent.change(screen.getByLabelText("Content"), {
      target: { value: "my unsaved draft" },
    });
    r.rerender(
      <Wrapper
        value={{
          ...editor,
          initial: { content: "changed remotely", version: 3 },
        }}
      />,
    );
    expect(
      (screen.getByLabelText("Content") as HTMLTextAreaElement).value,
    ).toBe("my unsaved draft");
  });
  it("sends CSRF on mutations and does not retry them", async () => {
    const fetch = vi
      .fn()
      .mockResolvedValueOnce(
        new Response(JSON.stringify({ csrf: "csrf-test" })),
      )
      .mockResolvedValueOnce(new Response("conflict", { status: 409 }));
    vi.stubGlobal("fetch", fetch);
    await api("/api/state");
    await expect(api("/api/tasks", "POST", { id: "task" })).rejects.toThrow(
      "409",
    );
    expect(fetch).toHaveBeenCalledTimes(2);
    expect(fetch.mock.calls[1][1].headers["X-CSRF-Token"]).toBe("csrf-test");
  });
  it("preserves the visible message offset when new content is inserted above it", () => {
    const r = render(
      <ReadingPane identity="test-scroll">
        <div key="1" data-message="1">
          first
        </div>
        <div key="2" data-message="2">
          reading
        </div>
      </ReadingPane>,
    );
    const el = screen.getByRole("region");
    Object.defineProperties(el, {
      scrollHeight: { value: 1000, configurable: true },
      clientHeight: { value: 200, configurable: true },
    });
    el.scrollTop = 300;
    const rect = (top: number) => ({
      top,
      bottom: top + 40,
      left: 0,
      right: 0,
      width: 0,
      height: 40,
      x: 0,
      y: top,
      toJSON() {},
    });
    vi.spyOn(el, "getBoundingClientRect").mockReturnValue(rect(0));
    const first = el.querySelector('[data-message="1"]')!;
    vi.spyOn(first, "getBoundingClientRect").mockReturnValue(rect(-50));
    const reading = el.querySelector('[data-message="2"]')!;
    vi.spyOn(reading, "getBoundingClientRect")
      .mockReturnValueOnce(rect(10))
      .mockReturnValueOnce(rect(10))
      .mockReturnValue(rect(70));
    r.rerender(
      <ReadingPane identity="test-scroll">
        <div key="0" data-message="0">
          inserted
        </div>
        <div key="1" data-message="1">
          first
        </div>
        <div key="2" data-message="2">
          reading
        </div>
      </ReadingPane>,
    );
    expect(el.scrollTop).toBe(360);
  });
});
