// @vitest-environment jsdom
import { act, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import Home from "../src/features/video-editor/home/VideoHome";
import { useAccountId } from "../src/platform/auth/AccountAccess";
const mock = vi.hoisted(() => ({
  list: vi.fn(),
  create: vi.fn(),
  detail: vi.fn(),
}));
vi.mock("@fpl/core-ui", () => ({
  WorkshopHomeFrame: (p: any) => (
    <section>
      <h1>{p.title}</h1>
      {p.links}
      <h2>{p.headline}</h2>
      {p.primaryAction}
      {p.secondaryAction}
      {p.mascot}
      {p.children}
    </section>
  ),
}));
vi.mock("@platform/api/client", () => ({
  api: {
    POST: mock.create,
    GET: (path: string, options: unknown) =>
      path === "/v1/video-editor/projects"
        ? mock.list(options)
        : mock.detail(path, options),
  },
  unwrap: (value: unknown) => value,
}));
vi.mock("../src/shared/ui/project-library/cards", () => ({
  ProjectCoverPreview: () => <span data-owner={useAccountId()} />,
}));
Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
let root: Root, host: HTMLDivElement, client: QueryClient;
beforeEach(() => {
  vi.clearAllMocks();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
});
afterEach(() => {
  act(() => root.unmount());
  client.clear();
  host.remove();
});
const buttons = () => [
  ...document.querySelectorAll<HTMLButtonElement>("button"),
];
const flush = async () => {
  await act(async () => {
    await new Promise((resolve) => setTimeout(resolve, 35));
  });
};
async function mount(write = true) {
  await act(async () => {
    root.render(
      <QueryClientProvider client={client}>
        <Home
          account={{
            id: "fixture-owner",
            permissions: write ? ["content.write"] : [],
          }}
          mascot={<span data-original-mascot="yes" />}
          navigateCore={vi.fn()}
        />
      </QueryClientProvider>,
    );
  });
  await flush();
}
function row(id: string, date: string) {
  return {
    id,
    title: id,
    updatedAt: date,
    document_count: 4,
    slide_count: 5,
    width: 1280,
    height: 720,
    first_slide: {},
    duration_ms: 60000,
    segment_count: 3,
    preview: { kind: "empty", version: "1" },
  };
}
it("shows only the newest three real records and retains the original mascot", async () => {
  const rows = [
    row("old", "2026-01-01"),
    row("middle", "2026-03-03"),
    row("new", "2026-04-04"),
    row("third", "2026-02-02"),
  ];
  mock.list.mockResolvedValue({ items: rows });
  await mount();
  expect([...host.querySelectorAll("h3")].map((e) => e.textContent)).toEqual([
    "new",
    "middle",
    "third",
  ]);
  expect(host.querySelectorAll('[data-original-mascot="yes"]')).toHaveLength(1);
  expect(host.querySelector("[data-owner=fixture-owner]")).not.toBeNull();
});
it("has an honest empty state and hides write actions for readonly accounts", async () => {
  mock.list.mockResolvedValue({ items: [] });
  await mount(false);
  expect(host.textContent).toContain("这里将展示");
  expect(host.textContent).not.toContain("新建项目");
});
it("offers retry without treating a failed read as an empty library", async () => {
  mock.list.mockRejectedValue(new Error("fixture unavailable"));
  await mount();
  expect(host.textContent).toContain("暂时无法读取");
  expect(host.textContent).not.toContain("这里将展示");
  mock.list.mockResolvedValue({ items: [row("recovered", "2026-11-27")] });
  await act(async () => {
    buttons()
      .find((e) => e.textContent === "重新加载")!
      .click();
  });
  await flush();
  expect(host.textContent).toContain("recovered");
});
it("prevents duplicate creation and retains failure feedback", async () => {
  mock.list.mockResolvedValue({ items: [] });
  let fail!: (e: Error) => void;
  mock.create.mockImplementation(
    () =>
      new Promise((_ok, reject) => {
        fail = reject;
      }),
  );
  await mount();
  await act(async () => {
    buttons()
      .find((e) => e.textContent?.includes("新建项目"))!
      .click();
  });

  await flush();
  expect(mock.create).toHaveBeenCalledTimes(1);
  expect(buttons().some((e) => e.disabled)).toBe(true);
  await act(async () => {
    fail(Object.assign(new Error("fixture create failure"), { status: 422 }));
  });
  await flush();
  expect(document.body.textContent).toContain("fixture create failure");
});

it("cancels the first list read, retries the same request and only reads after confirmation", async () => {
  let signal!: AbortSignal;
  mock.list
    .mockImplementationOnce((options: { signal: AbortSignal }) => {
      signal = options.signal;
      return new Promise(() => {});
    })
    .mockResolvedValue({ items: [] });
  mock.create
    .mockRejectedValueOnce(new TypeError("lost response"))
    .mockResolvedValueOnce({ id: "confirmed" });
  mock.detail
    .mockRejectedValueOnce(new TypeError("offline"))
    .mockRejectedValueOnce(Object.assign(new Error("gone"), { status: 404 }));
  await mount();
  const click = async (name: string) => {
    await act(async () =>
      buttons()
        .find((b) => b.textContent?.includes(name))!
        .click(),
    );
    await flush();
  };
  await click("新建项目");
  expect(signal.aborted).toBe(true);
  expect(mock.create).toHaveBeenCalledTimes(1);
  const [path, request] = mock.create.mock.calls[0];
  expect(path).toBe("/v1/video-editor/projects");
  expect(request.headers["X-FPL-Operation-ID"]).toBeTruthy();
  expect(request.body).toEqual({ title: "未命名剪辑" });
  await click("重试上次创建");
  expect(mock.create.mock.calls[1]).toEqual([path, request]);
  await click("重新读取项目");
  expect(mock.detail).toHaveBeenCalledTimes(2);
  expect(mock.detail).toHaveBeenCalledWith(
    "/v1/video-editor/projects/{project_id}",
    {
      params: { path: { project_id: "confirmed" } },
    },
  );
  expect(mock.create).toHaveBeenCalledTimes(2);
  expect(host.textContent).toContain("已删除");
  expect(host.textContent).not.toContain("放弃重试");
});
