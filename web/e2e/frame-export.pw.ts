// From web/: node_modules/.bin/playwright test -c e2e/playwright.config.ts frame-export
import { execFileSync } from "node:child_process";
import { readFile } from "node:fs/promises";
import { fileURLToPath } from "node:url";
import { expect, test, type Page } from "@playwright/test";
import { createServer, type ViteDevServer } from "vite";

let server: ViteDevServer;
let clip: Buffer;
test.beforeAll(async () => {
  clip = execFileSync("ffmpeg", [
    "-v",
    "error",
    "-f",
    "lavfi",
    "-i",
    "color=red:s=80x60:r=10:d=1",
    "-f",
    "lavfi",
    "-i",
    "color=blue:s=80x60:r=10:d=1",
    "-filter_complex",
    "[0:v][1:v]concat=n=2:v=1:a=0",
    "-c:v",
    "libvpx-vp9",
    "-f",
    "webm",
    "pipe:1",
  ]);
  server = await createServer({
    root: fileURLToPath(new URL("../", import.meta.url)),
    server: { host: "127.0.0.1", port: 0 },
    optimizeDeps: { entries: ["e2e/frame-export.html"] },
  });
  await server.listen();
});
test.afterAll(async () => {
  await server?.close();
});

for (const [format, extension] of [
  ["png", "png"],
  ["jpeg", "jpg"],
  ["webp", "webp"],
]) {
  test("seeks a synthetic clip and downloads " + format, async ({ page }) => {
    if (format === "webp")
      await page.setViewportSize({ width: 390, height: 844 });
    await openDialog(page);
    const preview = page.getByAltText("当前导出视频帧预览");
    const color = () =>
      preview.evaluate(async (image: HTMLImageElement) => {
        await image.decode();
        const canvas = document.createElement("canvas");
        const context = canvas.getContext("2d")!;
        context.drawImage(image, 0, 0, 1, 1);
        const [red, , blue] = context.getImageData(0, 0, 1, 1).data;
        return red - blue;
      });
    await expect(preview).toBeVisible();
    await expect.poll(color).toBeGreaterThan(200);
    await page.getByRole("slider", { name: "导出视频帧时间点" }).press("End");
    await expect.poll(color).toBeLessThan(-200);
    if (format !== "png") {
      await page.getByRole("combobox").click();
      await page.getByRole("option", { name: new RegExp(format, "i") }).click();
    }
    const download = page.waitForEvent("download");
    await page.getByRole("button", { name: "导出并保存" }).click();
    const file = await download;
    const filename = "demo_00-00-01-750." + extension;
    expect(file.suggestedFilename()).toBe(filename);
    await expect(page.getByTestId("saved")).toHaveText(
      filename + " image/" + format,
    );
    await expect(page.getByRole("dialog")).toHaveCount(0);
    const bytes = await readFile(await file.path());
    const decoded = await page.evaluate(async (base64) => {
      const data = Uint8Array.from(atob(base64), (char) => char.charCodeAt(0));
      const bitmap = await createImageBitmap(new Blob([data]));
      const canvas = document.createElement("canvas");
      const context = canvas.getContext("2d")!;
      context.drawImage(bitmap, 0, 0, 1, 1);
      const blue = context.getImageData(0, 0, 1, 1).data[2];
      const dimensions = [bitmap.width, bitmap.height];
      bitmap.close();
      return { blue, dimensions };
    }, bytes.toString("base64"));
    expect(decoded.dimensions).toEqual([80, 60]);
    expect(decoded.blue).toBeGreaterThan(200);
  });
}

async function openDialog(page: Page, hold = false) {
  await page.goto(
    new URL("e2e/frame-export.html", server.resolvedUrls!.local[0]).href,
  );
  await page.locator('input[type="file"]').setInputFiles({
    name: "sample.webm",
    mimeType: "video/webm",
    buffer: clip,
  });

  if (hold) await page.getByLabel("暂停保存").check();
  await page.getByRole("button", { name: "打开导出" }).click();
  await expect(page.getByRole("button", { name: "导出并保存" })).toBeEnabled();
}
test("pending export keeps shortcuts and focus away from the editor", async ({
  page,
}) => {
  await openDialog(page, true);
  await page.evaluate(() => {
    window.addEventListener("keydown", (event) => {
      if (
        !event.defaultPrevented &&
        ["Delete", "Backspace", "z", " "].includes(event.key)
      )
        document.body.dataset.shortcut = event.key;
    });
  });
  await page.getByRole("button", { name: "导出并保存" }).click();
  await expect(page.getByText("正在导出…")).toBeVisible();
  for (const key of [
    "Delete",
    "Control+z",
    "Space",
    "Tab",
    "Shift+Tab",
    "Backspace",
    "Escape",
  ])
    await page.keyboard.press(key);
  await expect(page.getByRole("dialog")).toBeFocused({ timeout: 1000 });
  expect(await page.locator("body").getAttribute("data-shortcut")).toBeNull();
});
test("keyboard focus stays inside the export dialog", async ({ page }) => {
  await openDialog(page);
  const close = page.getByRole("button", { name: "关闭视频帧导出设置" });
  await expect(close).toBeFocused();
  await page.keyboard.press("Shift+Tab");
  await expect(page.getByRole("button", { name: "导出并保存" })).toBeFocused({
    timeout: 1000,
  });
  await page.keyboard.press("Tab");
  await expect(close).toBeFocused();
});
test("a backdrop click returns focus to the opener", async ({ page }) => {
  await openDialog(page);
  await page.mouse.click(5, 5);
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(page.getByRole("button", { name: "打开导出" })).toBeFocused({
    timeout: 1000,
  });
});
