// Run with Node's test runner and Playwright on the module path; see README.md.
// Sessions seen only through the gateway had no Resume at all, a session
// couldn't carry the user's own line (备注) saying which task it was for,
// and there was no way to resume skipping the agent's permission prompts.
// Now: a session carries its note, edited in magpie's own dialog from the
// session's detail, shown under its title and found by the filter; a
// gateway session's Resume copies the command that picks it up where its
// agent keeps it; and Settings › General's Resume sessions row makes every
// Resume (and Open in terminal) the command that skips the prompts, where
// the agent has such a flag. In every language, Chromium and WebKit; no
// backend, the API is faked.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");
const at = (min) => new Date(Date.now() - min * 60e3).toISOString();
const N = "noted0000-0000-4000-8000-000000000001";
const C = "clear00000-0000-4000-8000-000000000002";
const G = "gateway000-0000-4000-8000-000000000003";

function sess(id, extra) {
  return {
    agent: "claude", id, title: id, cwd: "/work/proj", start: at(90), last: at(30), input: 4000, output: 300,
    cache_read: 0, cache_write: 0, size: 2048, models: [{ model: "deepseek-flash", requests: 3 }],
    deletable: true, transcript: true, resume: "claude --resume " + id,
    resume_skip: "claude --dangerously-skip-permissions --resume " + id,
    ...extra,
  };
}

function serve(lang, posts, notes) {
  const store = {
    sessions: [
      sess(N, { note: notes.get(N) || "" }),
      sess(C),
      sess(G, { cwd: "", read_only: true, gateway: true }),
    ],
    trash: [],
  };
  let settings = { lang, theme: "light", version: "test", dir: "/tmp/magpie", gateway: "http://127.0.0.1:3425" };
  return async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true};` });
    if (url.pathname === "/wails/runtime.js") return route.fulfill({ contentType: "text/javascript", body: "export const Window = {};" });
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings });
    if (url.pathname === "/api/plugins") return json({ plugins: [] });
    if (url.pathname === "/api/groups") return json({ groups: [] });
    if (url.pathname === "/api/settings") {
      // the settings as the server would keep them: the save merged in
      if (request.method() === "POST") {
        const body = request.postDataJSON();
        posts.push(body);
        settings = { ...settings, ...body };
      }
      return json(settings);
    }
    if (url.pathname === "/api/sessions/manage") {
      return json({
        agents: [{ agent: "claude", count: store.sessions.length, deletable: true, name: "Claude Code", icon: "claudecode-color" }],
        agent: "claude",
        sessions: store.sessions.map((s) => ({ ...s, note: notes.get(s.id) || "" })),
        terminal: false, trash: store.trash, recording: true, recorded: true,
      });
    }
    if (url.pathname === "/api/sessions/note") {
      const body = request.postDataJSON();
      const note = (body.note || "").trim();
      notes.set(body.id, note);
      return json({ note });
    }
    if (url.pathname === "/api/sessions/search") return json({ hits: [], searched: 3, total: 3 });
    if (url.pathname === "/api/sessions/said") return json({ hits: [], indexed: 3, total: 3 });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    try { await route.fulfill({ body: await fs.readFile(file), contentType }); } catch { await route.fulfill({ status: 404, body: "" }); }
  };
}

const KEYS = {
  addNote: "Add note",
  whichTask: "Which task this session is for",
  kept: "Kept in magpie on this computer only; the session's own files are never written.",
  noteSaved: "Note saved",
  noteRemoved: "Note removed",
  none: "None",
  ask: "Ask as the agent does",
  skip: "Skip permission prompts",
  resumeRow: "Resume sessions",
};

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of ["en", "zh", "zh-TW", "ja", "de"]) {
    test(`${engine} ${lang}: a session's own note, gateway resume and the skip mode`, async (t) => {
      const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
      t.after(() => browser.close());
      const page = await (await browser.newContext({ viewport: { width: 1000, height: 700 }, reducedMotion: "reduce" })).newPage();
      page.setDefaultTimeout(5000);
      page.setDefaultNavigationTimeout(60000);
      const errors = [];
      page.on("pageerror", (e) => errors.push(e.message));
      page.on("dialog", (d) => { errors.push("a browser dialog: " + d.message()); d.dismiss(); });
      const posts = [];
      const notes = new Map([[N, "写 APK 逆向分析"]]);
      await page.route("**/*", serve(lang, posts, notes));
      await page.goto("http://magpie.test/");
      const tr = (k, v) => page.evaluate(([k, v]) => t(k, v), [k, v]);
      if (lang !== "en") {
        const missing = await page.evaluate(([lang, keys]) => keys.filter((k) => !I18N[lang]?.[k]), [lang, Object.values(KEYS)]);
        assert.deepEqual(missing, [], `every new string has its ${lang}`);
      }
      await page.locator('#nav button[data-view="sessions"]').click();
      const view = page.locator("#view-sessions");
      const rowN = view.locator(`.row.sm-sess[data-id="${N}"]`);
      const rowC = view.locator(`.row.sm-sess[data-id="${C}"]`);
      const rowG = view.locator(`.row.sm-sess[data-id="${G}"]`);
      await rowN.waitFor();

      // the note the session carries is under its title
      const lineN = rowN.locator(".sm-note-line");
      assert.equal((await lineN.textContent()).trim(), "写 APK 逆向分析");
      assert.equal(await lineN.getAttribute("title"), "写 APK 逆向分析");
      assert.equal(await rowC.locator(".sm-note-line").count(), 0, "no note line where there is no note");

      // a gateway session resumes where its agent keeps it; its folder
      // starts folded like any but the first
      const gwFolder = view.locator(".row.sm-folder").filter({ hasText: await tr("Seen through the gateway") });
      if (await rowG.count() === 0) {
        await gwFolder.locator(".fold").click();
        await rowG.waitFor();
      }
      assert.equal(await rowG.locator(".sess-resume").count(), 1, "a gateway session has its Resume");
      const titleG = await rowG.locator(".sess-resume").getAttribute("title");
      assert(titleG.includes("claude --resume " + G), `gateway resume title: ${titleG}`);
      assert(!titleG.includes("--dangerously-skip-permissions"), "the plain command while skipping is off");

      // the note is edited from the session's detail
      await rowC.click();
      const det = page.locator(".sm-item.open .sess-detail");
      await det.waitFor();
      assert.equal((await det.locator(".sm-note-val").textContent()).trim(), await tr(KEYS.none));
      assert.equal((await det.locator(".sess-note-btn").textContent()).trim(), await tr("Add"));
      await det.locator(".sess-note-btn").click();
      const ask = page.locator("#modal .sm-ask");
      await ask.waitFor();
      assert.equal((await ask.locator(".ehead b").textContent()).trim(), await tr(KEYS.addNote));
      const input = ask.locator("input");
      assert.equal(await input.getAttribute("placeholder"), await tr(KEYS.whichTask));
      assert((await ask.locator(".sm-ask-small").textContent()).includes(await tr(KEYS.kept)));
      await input.fill("修复登录闪退");
      const notePosts = [];
      page.on("request", (req) => { if (req.url().endsWith("/api/sessions/note")) notePosts.push(req.postDataJSON()); });
      await input.press("Enter"); // Enter saves, as the button does
      await ask.waitFor({ state: "detached" });
      assert.deepEqual(notePosts, [{ agent: "claude", id: C, note: "修复登录闪退" }]);
      await rowC.locator(".sm-note-line").waitFor();
      assert.equal((await rowC.locator(".sm-note-line").textContent()).trim(), "修复登录闪退");
      // the open detail follows the save
      assert.equal((await det.locator(".sm-note-val").textContent()).trim(), "修复登录闪退");
      assert.equal((await det.locator(".sess-note-btn").textContent()).trim(), await tr("Edit"));

      // the filter finds a session by its note
      const filter = view.locator(".sm-filter");
      await filter.fill("登录闪退");
      await page.waitForTimeout(400);
      await rowC.waitFor();
      assert.equal(await rowN.count(), 0, "only the session whose note matches shows");
      await filter.fill("");
      await page.waitForTimeout(400);
      await rowN.waitFor();

      // cleared, the note is off the row and the detail — still open from
      // before, a second click would fold it away
      await det.locator(".sess-note-btn").click();
      await ask.waitFor();
      await ask.locator("input").fill("   ");
      notePosts.length = 0;
      await ask.locator(".bar button.primary").click();
      await ask.waitFor({ state: "detached" });
      assert.deepEqual(notePosts, [{ agent: "claude", id: C, note: "   " }], "the page sends what was typed, trimmed on the server");
      assert.equal(await rowC.locator(".sm-note-line").count(), 0, "a blank note comes off the row");
      assert.equal((await det.locator(".sm-note-val").textContent()).trim(), await tr(KEYS.none));

      // Settings › General's Resume sessions row turns skipping on, sent by
      // that row alone
      await page.locator("#prefs").click();
      const modeRow = page.locator("#sessionResumeModeRow");
      await modeRow.scrollIntoViewIfNeeded();
      assert((await modeRow.locator(".name").textContent()).includes(await tr(KEYS.resumeRow)));
      const segs = modeRow.locator("#sessionResumeModeSegs .opt");
      assert.equal(await segs.count(), 2);
      assert.equal((await segs.nth(0).textContent()).trim(), await tr(KEYS.ask));
      assert.equal((await segs.nth(1).textContent()).trim(), await tr(KEYS.skip));
      const savedOn = page.waitForResponse((r) => r.url().endsWith("/api/settings") && r.request().method() === "POST");
      await segs.nth(1).click();
      await savedOn;
      await page.waitForFunction(() => document.querySelectorAll("#sessionResumeModeSegs .opt")[1]?.classList.contains("on"));
      assert.equal(posts.at(-1)?.resumeSkipPermissions, true, "the choice is saved on its own");

      // every Resume is the skipping one now: the command it copies and the
      // one the detail shows, the gateway session's too
      await page.locator('#nav button[data-view="sessions"]').click();
      await rowN.waitFor();
      const titleNow = await rowN.locator(".sess-resume").getAttribute("title");
      assert(titleNow.includes("claude --dangerously-skip-permissions --resume " + N), `skip resume title: ${titleNow}`);
      assert((await rowG.locator(".sess-resume").getAttribute("title")).includes("--dangerously-skip-permissions"), "the gateway session's too");
      await rowN.click();
      await det.waitFor();
      const cmdShown = await page.evaluate(() => [...document.querySelectorAll(".sess-detail .sess-line")]
        .map((l) => [...l.querySelectorAll("code")].map((c) => c.textContent)).flat().filter(Boolean));
      assert(cmdShown.some((c) => c.includes("claude --dangerously-skip-permissions --resume " + N)), `detail's resume command: ${cmdShown}`);

      // and back off, the plain commands again
      posts.length = 0;
      await page.locator("#prefs").click();
      await modeRow.scrollIntoViewIfNeeded();
      const savedOff = page.waitForResponse((r) => r.url().endsWith("/api/settings") && r.request().method() === "POST");
      await page.locator("#sessionResumeModeSegs .opt").nth(0).click();
      await savedOff;
      await page.waitForFunction(() => document.querySelectorAll("#sessionResumeModeSegs .opt")[0]?.classList.contains("on"));
      assert.equal(posts.at(-1).resumeSkipPermissions, false);
      await page.locator('#nav button[data-view="sessions"]').click();
      await rowN.waitFor();
      const plain = await rowN.locator(".sess-resume").getAttribute("title");
      assert(plain.includes("claude --resume " + N) && !plain.includes("--dangerously"), `plain again: ${plain}`);

      assert.deepEqual(errors, []);
    });
  }
}
