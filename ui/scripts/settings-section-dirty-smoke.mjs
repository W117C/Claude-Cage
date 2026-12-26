// Leaving a settings section must ask before it drops an unsaved draft.
//
// The resource quota lives in the "环境与恢复" section. Switching to another
// section unmounts it, so a draft that is not guarded is silently lost.
// Closing the whole settings page already asks; this smoke covers the
// section switch that used to skip the check.
import assert from "node:assert/strict";
import { createWorkbench } from "./workbench-fixture.mjs";

const defaults = { automatic: true, memory_gib: 8, cpus: 6, disk_gib: 24 };
let allocation = defaults;
const { browser, page, errors } = await createWorkbench();
await page.route("**/api/environment/resources", async (route) => {
  if (route.request().method() === "POST") {
    const body = route.request().postDataJSON();
    if (body.allocation) allocation = body.allocation.automatic ? defaults : body.allocation;
    return route.fulfill({ json: { ok: true } });
  }
  return route.fulfill({ json: {
    ...allocation,
    running: false,
    configured_memory_bytes: defaults.memory_gib * 2 ** 30, configured_cpus: defaults.cpus,
    recommended_memory_bytes: defaults.memory_gib * 2 ** 30, recommended_cpus: defaults.cpus,
    half_memory_gib: 12, half_cpus: 6, max_memory_gib: 18, max_cpus: 9,
  } });
});

const nav = page.getByRole("navigation", { name: "设置分组" });
const memory = page.getByLabel("内存上限（GiB）", { exact: true });
const cpus = page.getByLabel("CPU 逻辑核心数", { exact: true });
try {
  await page.getByRole("button", { name: "设置", exact: true }).click();
  await nav.getByRole("button", { name: "环境与恢复", exact: true }).click();
  await memory.waitFor();

  // A clean section switch must not raise a confirmation.
  await nav.getByRole("button", { name: "关于", exact: true }).click();
  await page.getByRole("region", { name: "关于 Cage", exact: true }).waitFor();
  assert.equal(await page.getByRole("dialog").count(), 0, "a clean switch must not ask");

  // Back to the resources, change the draft, then leave the section.
  await nav.getByRole("button", { name: "环境与恢复", exact: true }).click();
  await memory.waitFor();
  await memory.fill("4");
  await cpus.fill("2");

  await nav.getByRole("button", { name: "关于", exact: true }).click();
  const discard = page.getByRole("dialog", { name: "放弃尚未保存的资源配置？", exact: true });
  await discard.waitFor();
  // Cancelling must keep the section and the draft.
  await discard.getByRole("button", { name: "取消", exact: true }).click();
  assert.equal(await memory.inputValue(), "4", "cancelling the switch kept the draft");
  assert.equal(await cpus.inputValue(), "2");

  // Leaving with the confirmation accepted drops the draft on purpose.
  await nav.getByRole("button", { name: "关于", exact: true }).click();
  await discard.waitFor();
  await discard.getByRole("button", { name: "放弃修改", exact: true }).click();
  await page.getByRole("region", { name: "关于 Cage", exact: true }).waitFor();

  // Returning to the section shows the saved values, not the dropped draft.
  await nav.getByRole("button", { name: "环境与恢复", exact: true }).click();
  await memory.waitFor();
  assert.equal(await memory.inputValue(), "8", "the abandoned draft must not come back");
  assert.equal(await cpus.inputValue(), "6");

  assert.deepEqual(errors, []);
  console.log("PASS: switching a settings section asks before dropping an unsaved resource draft");
} finally {
  await browser.close();
}
