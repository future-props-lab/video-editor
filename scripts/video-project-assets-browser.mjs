/** Real Chrome + native provider pages. API request context is read-only evidence. */
import { readFile, mkdir, writeFile } from 'node:fs/promises';
import { createRequire } from 'node:module';
import { resolve, dirname } from 'node:path';
import { fileURLToPath } from 'node:url';
import { createHash } from 'node:crypto';
import { redactBrowserTrace } from '../../../scripts/browser-trace.mjs';
const repo = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const {
  chromium,
  expect
} = createRequire(resolve(repo, 'web/package.json'))('@playwright/test');
const [manifest, output, phase, priorPath] = process.argv.slice(2),
  f = JSON.parse(await readFile(manifest, 'utf8'));
await mkdir(output, {
  recursive: true
});
const browser = await chromium.launch({
  channel: 'chrome',
  headless: true
});
const context = await browser.newContext({
  viewport: {
    width: 1440,
    height: 1000
  },
  acceptDownloads: true
});
await context.addCookies(Object.entries(f.cookies).map(([name, value]) => ({
  name,
  value,
  url: f.origin
})));
await context.tracing.start({
  screenshots: true,
  snapshots: true
});
const page = await context.newPage();
page.setDefaultTimeout(15000);
const report = {
  modelsCalled: 0,
  browserVersion: browser.version(),
  phase,
  errors: [],
  requests: [],
  expectedFailures: [],
  checks: [],
  screenshots: [],
  imageObservations: [],
  branding: [],
  staticRequests: [],
  failedRequests: [],
  humanReview: 'pending'
};
page.on('pageerror', error => report.errors.push(error.message));
page.on('response', response => {
  const url = new URL(response.url()),
    path = url.pathname;
  if (path.startsWith('/v1/')) report.requests.push({
    path,
    method: response.request().method(),
    status: response.status()
  });else if (url.origin === f.origin) report.staticRequests.push({
    path,
    status: response.status(),
    contentType: response.headers()['content-type']
  });
});
page.on('requestfailed', request => report.failedRequests.push({
  path: new URL(request.url()).pathname,
  error: request.failure()?.errorText
}));
const sha = bytes => createHash('sha256').update(bytes).digest('hex');
const visibleBrokenImages = () => page.locator('img').evaluateAll(images => images.filter(image => image.complete && image.naturalWidth === 0 && image.getAttribute('src') && image.getClientRects().length && getComputedStyle(image).visibility !== 'hidden').map(image => image.getAttribute('src')));
const assertBranding = async label => {
  await expect.poll(visibleBrokenImages).toEqual([]);
  const icon = page.locator('.workshop-brand > span > svg');
  await expect(icon).toBeVisible();
  await expect(icon).toHaveClass(/lucide-film/);
  await expect(page.locator('.workshop-brand > span > img')).toHaveCount(0);
  report.branding.push({
    label,
    width: page.viewportSize().width,
    applicationFallbackSVG: true,
    svgClass: await icon.getAttribute('class'),
    visibleBrokenImages: await visibleBrokenImages()
  });
};
const shot = async name => {
  const path = resolve(output, name + '.png');
  await page.screenshot({
    path,
    fullPage: true
  });
  report.screenshots.push(path);
  const broken = await page.locator('img').evaluateAll(images => images.filter(image => image.complete && image.naturalWidth === 0 && image.getAttribute('src')).map(image => ({
    src: image.getAttribute('src'),
    alt: image.alt
  })));
  for (const image of broken) {
    const url = new URL(image.src, f.origin);
    if (url.origin === f.origin) {
      const response = await context.request.get(url.toString());
      report.imageObservations.push({
        screenshot: name,
        src: url.pathname,
        alt: image.alt,
        status: response.status(),
        contentType: response.headers()['content-type'],
        decoded: false
      });
    }
  }
};
const responseFor = (method, suffix) => page.waitForResponse(r => r.request().method() === method && new URL(r.url()).pathname.endsWith(suffix));
const readyRow = name => page.locator('.ve-asset-wrap').filter({
  has: page.getByRole('button', {
    name: `预览素材“${name}”，双击添加到时间轴`,
    exact: true
  })
});
const assertOriginal = async id => {
  const r = await context.request.get(f.origin + `/v1/files/${id}/content`);
  expect(r.status()).toBe(200);
  expect(sha(await r.body())).toBe(f.sha256);
};
const inspectClipEffects = async screenshot => {
  await page.locator('[data-clip-id]').first().click();
  const inspector = page.locator('.ve-chroma-section');
  await inspector.scrollIntoViewIfNeeded();
  await expect(inspector.getByRole('checkbox', {
    name: '启用',
    exact: true
  })).toBeChecked();
  await expect(inspector.getByRole('button', {
    name: '蓝',
    exact: true
  })).toHaveAttribute('aria-pressed', 'true');
  await expect(inspector.getByRole('slider', {
    name: '相似度',
    exact: true
  })).toHaveValue('17');
  await shot(screenshot);
};
const removeClip = async () => {
  await page.locator('[data-clip-id]').first().click({
    button: 'right'
  });
  const wait = responseFor('POST', '/timeline/operations');
  await page.getByRole('menuitem', {
    name: '删除片段',
    exact: true
  }).click();
  expect((await wait).status()).toBe(200);
  await expect(page.locator('[data-clip-id]')).toHaveCount(0);
};
try {
  if (phase === 'restart') {
    const prior = JSON.parse(await readFile(priorPath, 'utf8'));
    await page.goto(prior.editorURL, {
      waitUntil: 'domcontentloaded'
    });
    await expect(readyRow(prior.renamed)).toHaveCount(1);
    await expect(page.getByRole('button', {
      name: `预览素材“${prior.copyName}”，双击添加到时间轴`,
      exact: true
    })).toHaveCount(0);
    let wait = responseFor('POST', '/timeline/operations');
    await readyRow(prior.renamed).getByRole('button', {
      name: `将“${prior.renamed}”添加到时间轴`,
      exact: true
    }).click();
    expect((await wait).status()).toBe(200);
    await inspectClipEffects('restart-default-effects');
    await removeClip();
    await assertOriginal(prior.assetId);
    const absent = await context.request.get(f.origin + `/v1/files/${prior.copyId}/content`);
    expect(absent.status()).toBe(404);
    await shot('same-root-restart');
    report.checks.push({
      kind: 'ui-restart-persistence',
      projectId: prior.projectId,
      assetId: prior.assetId,
      deletedCopyId: prior.copyId,
      originalSHA: f.sha256
    });
  } else {
    await page.goto(f.origin + '/apps/video-editor', {
      waitUntil: 'domcontentloaded'
    });
    await page.getByRole('button', {
      name: '浅色',
      exact: true
    }).first().click();
    await assertBranding('projects-wide-light');
    await shot('projects-wide-light');
    await page.getByRole('button', {
      name: '深色',
      exact: true
    }).first().click();
    await assertBranding('projects-wide-dark');
    await shot('projects-wide-dark');
    await page.getByRole('button', {
      name: '新建剪辑',
      exact: true
    }).first().click();
    await expect(page.getByLabel('上传素材（可多选）', {
      exact: true
    })).toBeAttached();
    report.editorURL = page.url();
    const projectMatch = new URL(page.url()).pathname.match(/projects\/([^/]+)/);
    expect(projectMatch).not.toBeNull();
    report.projectId = projectMatch[1];
    let wait = responseFor('POST', `/projects/${report.projectId}/assets`);
    await page.getByLabel('上传素材（可多选）', {
      exact: true
    }).setInputFiles(f.source);
    let r = await wait;
    expect(r.status()).toBe(200);
    const asset = await r.json();
    report.assetId = asset.id;
    const initialName = asset.displayName;
    await expect(readyRow(initialName).getByRole('button', {
      name: `将“${initialName}”添加到时间轴`,
      exact: true
    })).toBeEnabled({
      timeout: 60000
    });
    await readyRow(initialName).getByRole('button', {
      name: `预览素材“${initialName}”，双击添加到时间轴`,
      exact: true
    }).click();
    await expect(readyRow(initialName).locator('.ve-asset-main img')).toBeVisible();
    await expect.poll(() => readyRow(initialName).locator('.ve-asset-main img').evaluate(image => image.complete && image.naturalWidth > 0)).toBe(true);
    await expect(page.locator('.ve-source-stage img')).toBeVisible();
    await expect.poll(() => page.locator('.ve-source-stage img').evaluate(el => el.complete && el.naturalWidth > 0)).toBe(true);
    let downloadWait = page.waitForEvent('download');
    await readyRow(initialName).getByRole('button', {
      name: `下载素材“${initialName}”`,
      exact: true
    }).click();
    let download = await downloadWait;
    expect(await download.failure()).toBeNull();
    const originalFile = resolve(output, 'ui-original.png');
    await download.saveAs(originalFile);
    expect(sha(await readFile(originalFile))).toBe(f.sha256);
    await assertOriginal(asset.id);
    await shot('actual-upload-preview');
    report.checks.push({
      kind: 'ui-upload-preview-download',
      assetId: asset.id,
      bytes: (await readFile(f.source)).length,
      sha256: f.sha256
    });
    await readyRow(initialName).getByRole('button', {
      name: `重命名素材“${initialName}”`,
      exact: true
    }).click();
    const rename = page.getByRole('dialog', {
      name: '重命名素材',
      exact: true
    });
    report.renamed = '原生页面改名保留';
    await rename.getByLabel('素材名称', {
      exact: true
    }).fill(report.renamed);
    wait = responseFor('PATCH', `/assets/${asset.id}`);
    await rename.getByRole('button', {
      name: '保存名称',
      exact: true
    }).click();
    r = await wait;
    expect(r.status()).toBe(200);
    await expect(rename).toBeHidden();
    await page.getByRole('button', {
      name: '批量选择未分类中的素材',
      exact: true
    }).click();
    await page.getByRole('checkbox', {
      name: `选择素材“${report.renamed}”`,
      exact: true
    }).check();
    await page.getByRole('button', {
      name: '默认抠像',
      exact: true
    }).click();
    const chroma = page.locator('.ve-asset-chroma-dialog-card');
    await chroma.getByRole('checkbox', {
      name: '启用抠像',
      exact: true
    }).check();
    await chroma.getByRole('button', {
      name: '蓝',
      exact: true
    }).click();
    await chroma.getByRole('slider', {
      name: '相似度',
      exact: true
    }).focus();
    await page.keyboard.press('Home');
    for (let n = 0; n < 17; n++) await page.keyboard.press('ArrowRight');
    wait = responseFor('PATCH', `/assets/${asset.id}`);
    await chroma.getByRole('button', {
      name: '应用到选中',
      exact: true
    }).click();
    r = await wait;
    expect(r.status()).toBe(200);
    const edited = await r.json();
    expect(edited.defaultEffects.chromaKey.color).toBe('#0000ff');
    expect(edited.defaultEffects.chromaKey.similarity).toBe(17);
    await expect(chroma).toBeHidden();
    await page.getByRole('button', {
      name: '退出多选',
      exact: true
    }).click();
    await page.reload({
      waitUntil: 'domcontentloaded'
    });
    await expect(readyRow(report.renamed)).toHaveCount(1);
    await assertOriginal(asset.id);
    await shot('saved-name-effects');
    report.checks.push({
      kind: 'ui-name-effects-save-reload',
      assetId: asset.id,
      displayName: report.renamed,
      color: '#0000ff',
      similarity: 17
    });
    wait = responseFor('POST', '/timeline/operations');
    await readyRow(report.renamed).getByRole('button', {
      name: `将“${report.renamed}”添加到时间轴`,
      exact: true
    }).click();
    r = await wait;
    expect(r.status()).toBe(200);
    await expect(page.locator('[data-clip-id]')).toHaveCount(1);
    await inspectClipEffects('refreshed-default-effects');
    await readyRow(report.renamed).getByRole('button', {
      name: `删除素材“${report.renamed}”`,
      exact: true
    }).click();
    const confirm = page.getByRole('alertdialog', {
      name: `删除“${report.renamed}”？`,
      exact: true
    });
    wait = responseFor('DELETE', `/assets/${asset.id}`);
    await confirm.getByRole('button', {
      name: '确认删除',
      exact: true
    }).click();
    r = await wait;
    expect(r.status()).toBe(422);
    const denied = await r.json();
    expect(denied.code).toBe('asset_in_use');
    report.expectedFailures.push({
      path: new URL(r.url()).pathname,
      method: 'DELETE',
      status: 422,
      code: denied.code
    });
    await expect(confirm.getByRole('alert')).toContainText('时间轴');
    await assertOriginal(asset.id);
    await shot('timeline-reference-delete-refused');
    await confirm.getByRole('button', {
      name: '取消',
      exact: true
    }).click();
    await removeClip();
    report.checks.push({
      kind: 'ui-clip-reference-guard',
      status: 422,
      originalRetained: true,
      clipRemovedThroughUI: true
    });
    report.copyName = '原生独立副本';
    wait = responseFor('POST', `/projects/${report.projectId}/assets`);
    await page.getByLabel('上传素材（可多选）', {
      exact: true
    }).setInputFiles({
      name: report.copyName + '.png',
      mimeType: 'image/png',
      buffer: await readFile(f.source)
    });
    r = await wait;
    expect(r.status()).toBe(200);
    const copy = await r.json();
    report.copyId = copy.id;
    expect(copy.id).not.toBe(asset.id);
    await expect(readyRow(report.copyName).getByRole('button', {
      name: `删除素材“${report.copyName}”`,
      exact: true
    })).toBeEnabled({
      timeout: 60000
    });
    await assertOriginal(copy.id);
    await readyRow(report.copyName).getByRole('button', {
      name: `删除素材“${report.copyName}”`,
      exact: true
    }).click();
    const remove = page.getByRole('alertdialog', {
      name: `删除“${report.copyName}”？`,
      exact: true
    });
    wait = responseFor('DELETE', `/assets/${copy.id}`);
    await remove.getByRole('button', {
      name: '确认删除',
      exact: true
    }).click();
    r = await wait;
    expect(r.status()).toBe(200);
    expect((await r.json()).deleted).toBe(true);
    await expect(remove).toBeHidden();
    await expect(readyRow(report.copyName)).toHaveCount(0);
    await page.reload({
      waitUntil: 'domcontentloaded'
    });
    await expect(readyRow(report.copyName)).toHaveCount(0);
    await expect(readyRow(report.renamed)).toHaveCount(1);
    await assertOriginal(asset.id);
    report.checks.push({
      kind: 'ui-delete-independent-uploaded-copy',
      copyId: copy.id,
      originalPreserved: true
    });
    await shot('wide-editor-after-delete');
    await page.setViewportSize({
      width: 390,
      height: 844
    });
    await shot('narrow-editor-after-delete');
    await page.goto(f.origin + '/apps/video-editor', {
      waitUntil: 'domcontentloaded'
    });
    await page.getByRole('button', {
      name: '浅色',
      exact: true
    }).first().click();
    await assertBranding('narrow-projects-light');
    await shot('narrow-projects-light');
    await page.getByRole('button', {
      name: '深色',
      exact: true
    }).first().click();
    await assertBranding('narrow-projects-dark');
    await shot('narrow-projects-dark');
    report.checks.push({
      kind: 'viewport-theme-evidence',
      widths: [1440, 390],
      themes: ['light', 'dark'],
      humanReview: 'pending'
    });
  }
  expect(report.errors).toEqual([]);
  expect(report.staticRequests.filter(request => request.status >= 400)).toEqual([]);
  expect(report.failedRequests.filter(request => !request.error?.includes('ERR_ABORTED'))).toEqual([]);
  const unexpected = report.requests.filter(row => row.status >= 400 && !report.expectedFailures.some(expected => expected.path === row.path && expected.method === row.method && expected.status === row.status));
  expect(unexpected).toEqual([]);
  expect(report.requests.filter(row => row.method === 'POST' && /generation|\/runs$/.test(row.path))).toEqual([]);
} catch (error) {
  report.failure = String(error);
  process.exitCode = 1;
  await shot('failure').catch(() => {});
} finally {
  await context.tracing.stop({
    path: resolve(output, 'trace.zip')
  });
  await redactBrowserTrace(resolve(output, 'trace.zip'), Object.values(f.cookies));
  await writeFile(resolve(output, 'browser.json'), JSON.stringify(report, null, 2));
  await context.close();
  await browser.close();
}
