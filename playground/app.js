// Copyright 2026 The Alang Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// The alang playground: an editor, lessons, and a visual trace of agent
// activity, running the real interpreter compiled to WebAssembly.

import { lessons } from "./lessons.js";

const $ = (id) => document.getElementById(id);
const store = {
  get: (k, d = "") => localStorage.getItem("alang." + k) ?? d,
  set: (k, v) => (v === "" || v == null ? localStorage.removeItem("alang." + k) : localStorage.setItem("alang." + k, v)),
};

// ---------------------------------------------------------------- syntax

const KEYWORDS = new Set("def lambda if elif else for in return and or not is pass try except spawn await".split(" "));
const CONSTANTS = new Set(["True", "False", "None"]);
const BUILTINS = new Set(
  ("print repr str int float bool type len list dict range map pmap race as_completed filter reduce sum min max " +
    "sorted enumerate zip any all flatten join split keys values items get abs round partial json parse_json " +
    "read write env now sleep input error assert exit load tool agent swarm mcp fs llm bash")
    .split(" "),
);
const TAGS = /^(\s*)(for|if|elif|else|end)\b/;

const esc = (s) => s.replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" })[c]);
const span = (cls, text) => `<span class="tk-${cls}">${esc(text)}</span>`;

// highlight returns src as HTML with token spans.
function highlight(src) {
  let out = "";
  let i = 0;
  let prevWord = "";
  const at = (re) => {
    re.lastIndex = i;
    const m = re.exec(src);
    return m ? m[0] : null;
  };
  while (i < src.length) {
    let m;
    if ((m = at(/#[^\n]*/y))) {
      out += span("comment", m);
    } else if ((m = at(/[rRfF]{0,2}(?:"""|'''|"|')/y))) {
      const s = scanString(src, i, m);
      out += s.html;
      m = src.slice(i, s.end);
    } else if ((m = at(/(?:\d[\d_]*(?:\.\d[\d_]*)?|\.\d[\d_]*)(?:[eE][+-]?\d+)?/y))) {
      out += span("number", m);
    } else if ((m = at(/@[A-Za-z_]\w*/y))) {
      out += span("decorator", m);
    } else if ((m = at(/[A-Za-z_]\w*/y))) {
      if (prevWord === "def") out += span("def", m);
      else if (KEYWORDS.has(m)) out += span("keyword", m);
      else if (CONSTANTS.has(m)) out += span("const", m);
      else if (BUILTINS.has(m)) out += span("builtin", m);
      else out += esc(m);
      prevWord = m;
      i += m.length;
      continue;
    } else if ((m = at(/\|>|->/y))) {
      out += span("op", m);
    } else {
      m = src[i];
      out += esc(m);
    }
    if (!/^\s+$/.test(m)) prevWord = "";
    i += m.length;
  }
  return out;
}

// scanString highlights the string literal starting at i, whose prefix and
// opening quote are open. In f-strings, {expressions} are highlighted as code.
function scanString(src, i, open) {
  const quote = open.replace(/^[rRfF]+/, "");
  const raw = /[rR]/.test(open);
  const f = /[fF]/.test(open);
  const triple = quote.length === 3;
  let j = i + open.length;
  let html = "";
  let chunk = open;
  const flush = () => {
    if (chunk) html += span("string", chunk);
    chunk = "";
  };
  while (j < src.length) {
    if (src.startsWith(quote, j)) {
      chunk += quote;
      j += quote.length;
      flush();
      return { html, end: j };
    }
    const c = src[j];
    if (c === "\n" && !triple) break;
    if (c === "\\" && !raw) {
      chunk += src.slice(j, j + 2);
      j += 2;
      continue;
    }
    if (f && c === "{") {
      if (src[j + 1] === "{") {
        chunk += "{{";
        j += 2;
        continue;
      }
      const close = matchBrace(src, j);
      if (close < 0) break;
      flush();
      let inner = src.slice(j + 1, close);
      const tag = TAGS.exec(inner);
      if (tag) {
        html += span("tag", "{" + tag[1] + tag[2]) + highlight(inner.slice(tag[0].length)) + span("tag", "}");
      } else {
        html += span("interp", "{") + highlight(inner) + span("interp", "}");
      }
      j = close + 1;
      continue;
    }
    chunk += c;
    j++;
  }
  flush();
  return { html, end: j };
}

function matchBrace(src, j) {
  let depth = 0;
  for (let k = j; k < src.length; k++) {
    const c = src[k];
    if (c === "{") depth++;
    else if (c === "}" && --depth === 0) return k;
    else if (c === '"' || c === "'") {
      const end = src.indexOf(c, k + 1);
      if (end < 0) return -1;
      k = end;
    }
  }
  return -1;
}

// ---------------------------------------------------------------- markdown

// looksLikeMarkdown reports whether text has unmistakable Markdown in it,
// so plain output such as lists of numbers is left alone.
function looksLikeMarkdown(s) {
  if (/^#{1,6} \S/m.test(s) || /^\s*(```|~~~)/m.test(s) || /\*\*[^*\n]+\*\*/.test(s)) return true;
  if (/\[[^\]\n]+\]\(https?:\/\/[^)\s]+\)/.test(s)) return true;
  if (/^\s*\|.*\|\s*\n\s*\|?[\s:|-]*-[\s:|-]*$/m.test(s)) return true;
  return (s.match(/^\s*([-*+]|\d+[.)]) \S/gm) || []).length >= 2;
}

function inlineMd(s) {
  const codes = [];
  s = s.replace(/`([^`\n]+)`/g, (_, c) => `\u0000${codes.push(c) - 1}\u0000`);
  s = esc(s)
    .replace(/\[([^\]]+)\]\((https?:\/\/[^\s)]+)\)/g, '<a href="$2" target="_blank" rel="noopener noreferrer">$1</a>')
    .replace(/\*\*([^*]+)\*\*|__([^_]+)__/g, (_, a, b) => `<strong>${a ?? b}</strong>`)
    .replace(/(^|[^*\w])\*([^*\s](?:[^*]*[^*\s])?)\*(?!\w)/g, "$1<em>$2</em>")
    .replace(/(^|[^_\w])_([^_\s](?:[^_]*[^_\s])?)_(?!\w)/g, "$1<em>$2</em>")
    .replace(/~~([^~]+)~~/g, "<del>$1</del>");
  return s.replace(/\u0000(\d+)\u0000/g, (_, i) => `<code>${esc(codes[i])}</code>`);
}

const LIST_ITEM = /^(\s*)([-*+]|\d+[.)])\s+(.*)$/;
const TABLE_SEP = /^\s*\|?\s*:?-+:?\s*(\|\s*:?-+:?\s*)*\|?\s*$/;

// renderMarkdown renders a safe subset of Markdown: headings, paragraphs,
// emphasis, code, links, lists, quotes, rules and tables. With breaks,
// line breaks inside paragraphs are kept, as chat replies expect.
function renderMarkdown(src, { breaks = false } = {}) {
  const lines = src.replace(/\r/g, "").split("\n");
  const startsBlock = (l, next) =>
    /^#{1,6}\s/.test(l) || /^\s*(```|~~~)/.test(l) || /^\s*>/.test(l) || LIST_ITEM.test(l) ||
    /^\s*([-*_])(\s*\1){2,}\s*$/.test(l) || (l.includes("|") && next !== undefined && TABLE_SEP.test(next) && next.includes("-"));
  let html = "";
  let i = 0;
  while (i < lines.length) {
    const line = lines[i];
    let m;
    if (!line.trim()) {
      i++;
    } else if ((m = /^\s*(```|~~~)\s*([\w+-]*)/.exec(line))) {
      const body = [];
      for (i++; i < lines.length && !lines[i].trim().startsWith(m[1]); i++) body.push(lines[i]);
      i++;
      const code = body.join("\n");
      html += `<pre class="md-code"><code>${/^(alang|al|python|py)$/i.test(m[2]) ? highlight(code) : esc(code)}</code></pre>`;
    } else if ((m = /^(#{1,6})\s+(.*?)[\s#]*$/.exec(line))) {
      html += `<h${m[1].length}>${inlineMd(m[2])}</h${m[1].length}>`;
      i++;
    } else if (/^\s*([-*_])(\s*\1){2,}\s*$/.test(line)) {
      html += "<hr>";
      i++;
    } else if (/^\s*>/.test(line)) {
      const body = [];
      while (i < lines.length && /^\s*>/.test(lines[i])) body.push(lines[i++].replace(/^\s*> ?/, ""));
      html += `<blockquote>${renderMarkdown(body.join("\n"), { breaks })}</blockquote>`;
    } else if (line.includes("|") && TABLE_SEP.test(lines[i + 1] ?? "") && lines[i + 1].includes("-")) {
      const cells = (l) => l.trim().replace(/^\|/, "").replace(/\|$/, "").split("|").map((c) => c.trim());
      const align = cells(lines[i + 1]).map((c) => (c.endsWith(":") ? (c.startsWith(":") ? "center" : "right") : ""));
      const row = (cs, tag) => "<tr>" + cs.map((c, k) => `<${tag}${align[k] ? ` style="text-align:${align[k]}"` : ""}>${inlineMd(c)}</${tag}>`).join("") + "</tr>";
      let t = `<table><thead>${row(cells(line), "th")}</thead><tbody>`;
      for (i += 2; i < lines.length && lines[i].includes("|") && lines[i].trim(); i++) t += row(cells(lines[i]), "td");
      html += t + "</tbody></table>";
    } else if (LIST_ITEM.test(line)) {
      const list = renderList(lines, i, LIST_ITEM.exec(line)[1].length);
      html += list.html;
      i = list.i;
    } else {
      const para = [];
      while (i < lines.length && lines[i].trim() && !(para.length && startsBlock(lines[i], lines[i + 1]))) para.push(lines[i++].trim());
      html += `<p>${para.map(inlineMd).join(breaks ? "<br>" : " ")}</p>`;
    }
  }
  return html;
}

function renderList(lines, i, indent) {
  const ordered = /^\s*\d/.test(lines[i]);
  const items = [];
  while (i < lines.length) {
    const m = LIST_ITEM.exec(lines[i]);
    if (!m) {
      const l = lines[i];
      if (!l.trim()) {
        const next = LIST_ITEM.exec(lines[i + 1] ?? "");
        if (!next || next[1].length < indent) break;
        i++;
      } else if (items.length && /^\s+/.test(l)) {
        items.at(-1).text += " " + l.trim();
        i++;
      } else break;
      continue;
    }
    if (m[1].length < indent) break;
    if (m[1].length > indent && items.length) {
      const sub = renderList(lines, i, m[1].length);
      items.at(-1).sub += sub.html;
      i = sub.i;
      continue;
    }
    items.push({ text: m[3], sub: "" });
    i++;
  }
  const li = items.map(({ text, sub }) => {
    const task = /^\[([ xX])\]\s+(.*)$/.exec(text);
    const body = task ? `<span class="md-check">${task[1] === " " ? "☐" : "☑"}</span> ${inlineMd(task[2])}` : inlineMd(text);
    return `<li>${body}${sub}</li>`;
  });
  const tag = ordered ? "ol" : "ul";
  return { html: `<${tag}>${li.join("")}</${tag}>`, i };
}

// mdBlock returns an element showing text as rendered Markdown, with a
// button to switch to the raw text.
function mdBlock(text, cls = "") {
  const d = document.createElement("div");
  d.className = "md " + cls;
  const body = document.createElement("div");
  body.className = "md-body";
  body.innerHTML = renderMarkdown(text, { breaks: true });
  const raw = document.createElement("pre");
  raw.className = "md-raw";
  raw.textContent = text;
  raw.hidden = true;
  const toggle = document.createElement("button");
  toggle.className = "md-toggle";
  toggle.textContent = "raw";
  toggle.title = "Show the text as it was written";
  toggle.onclick = (e) => {
    e.stopPropagation();
    raw.hidden = !raw.hidden;
    body.hidden = !raw.hidden;
    toggle.textContent = raw.hidden ? "raw" : "rendered";
  };
  d.append(toggle, body, raw);
  return d;
}

// ---------------------------------------------------------------- editor

const code = $("code");
const hl = $("highlight");
const gutter = $("gutter");
let errorLine = 0;
let tabTraps = true; // Esc releases Tab so keyboard users can leave the editor

function render() {
  const src = code.value;
  hl.innerHTML = highlight(src) + "\n\n";
  const n = src.split("\n").length;
  if (gutter.dataset.n != n) {
    gutter.textContent = Array.from({ length: n }, (_, k) => k + 1).join("\n") + "\n\n";
    gutter.dataset.n = n;
  }
  syncScroll();
}

function syncScroll() {
  hl.scrollTop = code.scrollTop;
  hl.scrollLeft = code.scrollLeft;
  gutter.scrollTop = code.scrollTop;
  const mark = $("error-mark");
  mark.hidden = !errorLine;
  if (errorLine) mark.style.top = `${14 + (errorLine - 1) * 22.4 - code.scrollTop}px`;
}

function setCode(src) {
  code.value = src;
  errorLine = 0;
  code.scrollTop = 0;
  render();
}

// insert replaces the selection, keeping the browser's undo history.
function insert(text) {
  if (!document.execCommand(text ? "insertText" : "delete", false, text)) {
    code.setRangeText(text, code.selectionStart, code.selectionEnd, "end");
    onEdit();
  }
}

function selectedLines() {
  const v = code.value;
  const start = v.lastIndexOf("\n", code.selectionStart - 1) + 1;
  let end = v.indexOf("\n", code.selectionEnd - (code.selectionEnd > code.selectionStart && v[code.selectionEnd - 1] === "\n" ? 1 : 0));
  if (end < 0) end = v.length;
  return { start, end, text: v.slice(start, end) };
}

function editLines(fn) {
  const { start, end, text } = selectedLines();
  const next = text.split("\n").map(fn).join("\n");
  code.setSelectionRange(start, end);
  insert(next);
  code.setSelectionRange(start, start + next.length);
}

code.addEventListener("keydown", (e) => {
  const mod = e.ctrlKey || e.metaKey;
  if (mod && e.key === "Enter") {
    e.preventDefault();
    run();
  } else if (e.key === "Escape") {
    tabTraps = false;
  } else if (e.key === "Tab" && tabTraps) {
    e.preventDefault();
    if (e.shiftKey) editLines((l) => l.replace(/^ {1,4}/, ""));
    else if (code.selectionStart !== code.selectionEnd && code.value.slice(code.selectionStart, code.selectionEnd).includes("\n"))
      editLines((l) => "    " + l);
    else insert("    ");
  } else if (e.key === "Enter" && !mod && !e.shiftKey && !e.altKey) {
    e.preventDefault();
    const v = code.value;
    const lineStart = v.lastIndexOf("\n", code.selectionStart - 1) + 1;
    const line = v.slice(lineStart, code.selectionStart);
    let indent = line.match(/^ */)[0];
    if (/:\s*(#.*)?$/.test(line)) indent += "    ";
    insert("\n" + indent);
  } else if (e.key === "Backspace" && code.selectionStart === code.selectionEnd) {
    const v = code.value;
    const lineStart = v.lastIndexOf("\n", code.selectionStart - 1) + 1;
    const before = v.slice(lineStart, code.selectionStart);
    if (before.length > 0 && /^ +$/.test(before)) {
      e.preventDefault();
      const n = before.length % 4 || 4;
      code.setSelectionRange(code.selectionStart - n, code.selectionStart);
      insert("");
    }
  } else if (mod && e.key === "/") {
    e.preventDefault();
    const { text } = selectedLines();
    const lines = text.split("\n").filter((l) => l.trim());
    const commented = lines.length > 0 && lines.every((l) => /^\s*#/.test(l));
    editLines((l) => (commented ? l.replace(/^(\s*)# ?/, "$1") : l.trim() ? l.replace(/^(\s*)/, "$1# ") : l));
  } else {
    tabTraps = true;
  }
});

function onEdit() {
  errorLine = 0;
  render();
  if (current >= 0) store.set("code." + current, code.value === lessons[current].code ? "" : code.value);
  else store.set("scratch", code.value);
}
code.addEventListener("input", onEdit);
code.addEventListener("scroll", syncScroll);

// ---------------------------------------------------------------- lessons

let current = 0; // lesson index, or -1 for the scratchpad
const done = new Set(JSON.parse(store.get("done", "[]")));

function renderSidebar() {
  const list = $("lesson-list");
  list.innerHTML = "";
  let chapter = "";
  lessons.forEach((l, i) => {
    if (l.chapter !== chapter) {
      chapter = l.chapter;
      const h = document.createElement("div");
      h.className = "chapter-title";
      h.textContent = chapter;
      list.append(h);
    }
    const b = document.createElement("button");
    b.className = "lesson-item" + (i === current ? " active" : "") + (done.has(i) ? " done" : "");
    b.innerHTML = `<span class="num">${done.has(i) ? "✓" : i + 1}</span><span>${esc(l.title)}</span>`;
    b.onclick = () => openLesson(i);
    list.append(b);
  });
  $("scratch-btn").classList.toggle("active", current === -1);
  $("progress-bar").style.width = `${(100 * done.size) / lessons.length}%`;
}

function openLesson(i) {
  current = i;
  const lesson = $("lesson");
  if (i >= 0) {
    const l = lessons[i];
    $("lesson-chapter").textContent = `${l.chapter} · ${i + 1} of ${lessons.length}`;
    $("lesson-title").textContent = l.title;
    $("lesson-text").innerHTML = renderMarkdown(l.text);
    $("prev-btn").disabled = i === 0;
    $("next-btn").disabled = i === lessons.length - 1;
    $("reset-btn").hidden = false;
    setCode(store.get("code." + i) || l.code);
    history.replaceState(null, "", `#lesson=${i + 1}`);
  } else {
    $("lesson-chapter").textContent = "Scratchpad";
    $("lesson-title").textContent = "Write anything";
    $("lesson-text").innerHTML = renderMarkdown(
      "Your own space to experiment. It is saved in this browser.",
    );
    $("prev-btn").disabled = true;
    $("next-btn").disabled = false;
    $("reset-btn").hidden = true;
    setCode(store.get("scratch") || "# write some alang\n");
    history.replaceState(null, "", "#scratch");
  }
  lesson.scrollTop = 0;
  renderSidebar();
  $("sidebar").classList.remove("open");
  clearOutput();
}

$("prev-btn").onclick = () => current > 0 && openLesson(current - 1);
$("next-btn").onclick = () => openLesson(current < 0 ? 0 : current + 1);
$("reset-btn").onclick = () => {
  store.set("code." + current, "");
  setCode(lessons[current].code);
};
$("scratch-btn").onclick = () => openLesson(-1);
$("menu-btn").onclick = () => $("sidebar").classList.toggle("open");

// ---------------------------------------------------------------- output

const output = $("output");
let pending = []; // output chunks waiting for the next frame

function clearOutput() {
  output.innerHTML = `<div class="placeholder">Press <kbd>▶ Run</kbd> or <kbd>Ctrl</kbd>+<kbd>Enter</kbd> to run the program.</div>`;
  clearTrace();
}

function write(kind, text) {
  pending.push([kind, text]);
  if (pending.length === 1) requestAnimationFrame(flushOutput);
}

function flushOutput() {
  const atBottom = output.parentElement.scrollHeight - output.parentElement.scrollTop - output.parentElement.clientHeight < 40;
  for (const [kind, text] of pending) {
    const last = output.lastElementChild;
    if (kind === "out" && looksLikeMarkdown(text)) {
      output.append(mdBlock(text));
    } else if (last && last.dataset.kind === kind) {
      last.textContent += text;
    } else {
      const s = document.createElement("span");
      s.dataset.kind = kind;
      s.className = "out-" + kind;
      s.textContent = text;
      output.append(s);
    }
  }
  pending = [];
  if (atBottom) output.parentElement.scrollTop = output.parentElement.scrollHeight;
}

function block(cls, text, hint) {
  flushOutput();
  const d = document.createElement("div");
  d.className = cls;
  d.textContent = text;
  if (hint) {
    const h = document.createElement("div");
    h.className = "hint";
    h.textContent = hint;
    d.append(h);
  }
  output.append(d);
  output.parentElement.scrollTop = output.parentElement.scrollHeight;
}

function errorHint(msg) {
  if (/Failed to fetch|NetworkError|Load failed/i.test(msg))
    return "The browser could not reach the model provider. Check your connection and API key under Models.";
  if (/401|authentication|invalid x-api-key|API key not valid/i.test(msg)) return "The API key was rejected. Check it under Models.";
  if (/not available in the playground/.test(msg)) return "Files, shell commands and MCP servers need the command-line version of alang.";
  return "";
}

// ---------------------------------------------------------------- trace

const timeline = $("timeline");
const events = $("events");
let runs = new Map(); // run id -> {agent, start, end, failed, ticks, card}
let t0 = 0;
let traceCount = 0;
let ticking = false;

function clearTrace() {
  runs = new Map();
  colors.clear();
  traceCount = 0;
  timeline.innerHTML = "";
  events.innerHTML = `<div class="placeholder">Agent activity appears here: when each agent starts and finishes, and every tool it calls.</div>`;
  $("trace-count").hidden = true;
}

// color gives each agent a distinct color, in order of appearance.
const colors = new Map();
function color(name) {
  if (!colors.has(name)) colors.set(name, `hsl(${(250 + colors.size * 137.5) % 360} 65% 62%)`);
  return colors.get(name);
}

const secs = (ms) => (ms / 1000).toFixed(ms < 10000 ? 2 : 1) + "s";

function pretty(s) {
  try {
    return JSON.stringify(JSON.parse(s), null, 2);
  } catch {
    return s;
  }
}

function oneLine(s, n = 80) {
  s = String(s ?? "").replace(/\s+/g, " ").trim();
  return s.length > n ? s.slice(0, n) + "…" : s;
}

function trace(e) {
  const now = performance.now() - t0;
  if (traceCount++ === 0) events.innerHTML = "";
  $("trace-count").hidden = false;
  $("trace-count").textContent = traceCount;

  let r = runs.get(e.run);
  if (!r) {
    r = { agent: e.agent, start: now, end: null, failed: false, ticks: [], card: null };
    runs.set(e.run, r);
  }
  let icon, what, body, cls = "";
  switch (e.kind) {
    case "start":
      icon = "▶";
      what = "started: " + oneLine(e.input);
      body = e.input;
      break;
    case "tool_call":
      icon = "🔧";
      what = `calls ${e.tool}(${oneLine(e.input, 60)})`;
      body = pretty(e.input);
      cls = "tool";
      r.ticks.push(now);
      break;
    case "tool_result":
      icon = e.isError ? "⚠" : "↩";
      what = `${e.tool} → ${oneLine(e.output, 60) || "(empty)"}`;
      body = e.output;
      cls = "tool" + (e.isError ? " error" : "");
      break;
    case "permission":
      icon = e.isError ? "⛔" : "✅";
      what = `${e.isError ? "denied" : "allowed"} ${e.tool}` + (e.isError ? ": " + oneLine(e.output.replace(/^denied: /, ""), 60) : "");
      body = pretty(e.input);
      cls = "tool" + (e.isError ? " error" : "");
      break;
    case "text":
      icon = "💬";
      what = "says: " + oneLine(e.output);
      body = e.output;
      break;
    case "done":
      r.end = now;
      r.failed = e.isError;
      icon = e.isError ? "✗" : "✓";
      what = (e.isError ? "failed: " : "finished: ") + oneLine(e.output);
      body = e.output;
      cls = e.isError ? "error" : "";
      break;
    default:
      return;
  }
  const card = document.createElement("div");
  card.className = "ev " + cls;
  card.style.setProperty("--c", color(e.agent));
  card.innerHTML =
    `<div class="ev-head"><span class="ev-icon"></span><span class="ev-agent"></span>` +
    `<span class="ev-what"></span><span class="ev-time">+${secs(now)}</span></div><div class="ev-body"></div>`;
  card.querySelector(".ev-icon").textContent = icon;
  card.querySelector(".ev-agent").textContent = e.agent;
  card.querySelector(".ev-what").textContent = what;
  const evBody = card.querySelector(".ev-body");
  if ((e.kind === "done" || e.kind === "text" || e.kind === "start") && body && looksLikeMarkdown(body)) {
    evBody.classList.add("rich");
    evBody.append(mdBlock(body));
  } else {
    evBody.textContent = body || "(empty)";
  }
  card.querySelector(".ev-head").onclick = () => card.classList.toggle("open");
  if (e.kind === "start") r.card = card;
  const tab = events.parentElement;
  const atBottom = tab.scrollHeight - tab.scrollTop - tab.clientHeight < 40;
  events.append(card);
  if (atBottom) tab.scrollTop = tab.scrollHeight;
  drawTimeline();
}

function drawTimeline(final) {
  if (runs.size === 0) return;
  const now = performance.now() - t0;
  let total = 0;
  for (const r of runs.values()) total = Math.max(total, r.end ?? now);
  if (!final) total = Math.max(total, now);
  total = Math.max(total, 1);
  const pct = (t) => `${(100 * t) / total}%`;

  const rows = [`<div class="tl-axis"><span>0s</span><span>${secs(total / 2)}</span><span>${secs(total)}</span></div>`];
  for (const [id, r] of runs) {
    const end = r.end ?? (final ? total : now);
    const cls = "tl-bar" + (r.end == null && !final ? " open" : "") + (r.failed ? " failed" : "");
    const ticks = r.ticks.map((t) => `<div class="tl-tick" style="left:${pct(t)}" title="tool call at +${secs(t)}"></div>`).join("");
    rows.push(
      `<div class="tl-row"><div class="tl-label" style="color:${color(r.agent)}" title="${esc(r.agent)}">${esc(r.agent)}</div>` +
        `<div class="tl-track"><div class="${cls}" data-run="${id}" style="left:${pct(r.start)};width:${pct(end - r.start)};background-color:${color(r.agent)}" ` +
        `title="${esc(r.agent)}: ${secs(end - r.start)}"></div>${ticks}</div></div>`,
    );
  }
  timeline.innerHTML = rows.join("");
}

timeline.addEventListener("click", (e) => {
  const bar = e.target.closest(".tl-bar");
  const r = bar && runs.get(Number(bar.dataset.run));
  if (!r?.card) return;
  r.card.scrollIntoView({ behavior: "smooth", block: "center" });
  r.card.classList.add("highlight", "open");
  setTimeout(() => r.card.classList.remove("highlight"), 1200);
});

function tick() {
  if (!ticking) return;
  drawTimeline();
  setTimeout(() => requestAnimationFrame(tick), 100);
}

// ---------------------------------------------------------------- tabs

document.querySelectorAll(".tab").forEach((tab) => {
  tab.onclick = () => {
    document.querySelectorAll(".tab").forEach((t) => t.classList.toggle("active", t === tab));
    $("output-tab").hidden = tab.dataset.tab !== "output";
    $("trace-tab").hidden = tab.dataset.tab !== "trace";
  };
});

// ---------------------------------------------------------------- running

let running = false;

async function run() {
  if (running || !globalThis.alang) return;
  running = true;
  ticking = true;
  errorLine = 0;
  render();
  output.innerHTML = "";
  pending = [];
  clearTrace();
  $("run-btn").hidden = true;
  $("stop-btn").hidden = false;
  const status = $("status");
  status.textContent = "running";
  status.className = "status running";
  t0 = performance.now();
  tick();

  const res = await globalThis.alang.run(code.value, settings(), (e) => {
    if (e.type === "trace") trace(e);
    else write(e.type, e.text);
  });

  const elapsed = performance.now() - t0;
  running = false;
  ticking = false;
  drawTimeline(true);
  flushOutput();
  if (res.error) {
    const m = /line (\d+):\d+/.exec(res.error);
    if (m) {
      errorLine = Number(m[1]);
      render();
    }
    block("out-error", res.error, errorHint(res.error));
  } else if (res.exit !== undefined) {
    block("out-meta", `exit(${res.exit})`);
  } else if (res.text !== undefined && looksLikeMarkdown(res.text)) {
    output.append(mdBlock(res.text, "out-value"));
    output.parentElement.scrollTop = output.parentElement.scrollHeight;
  } else if (res.value !== undefined) {
    block("out-value", res.value);
  }
  if (!output.childElementCount) block("out-meta", "(no output)");
  status.className = "status";
  status.textContent = `${res.error ? "failed" : "done"} in ${secs(elapsed)}`;
  $("run-btn").hidden = false;
  $("stop-btn").hidden = true;

  if (!res.error && current >= 0 && !done.has(current)) {
    done.add(current);
    store.set("done", JSON.stringify([...done]));
    renderSidebar();
  }
}

$("run-btn").onclick = run;
$("stop-btn").onclick = () => globalThis.alang?.cancel();
document.addEventListener("keydown", (e) => {
  if ((e.ctrlKey || e.metaKey) && e.key === "Enter" && e.target !== code) {
    e.preventDefault();
    run();
  }
});

// ---------------------------------------------------------------- settings

// env holds the keys and model from the environment, when the page is
// served by `go run ./cmd/playground`. Settings saved in the page win.
let env = {};

async function loadEnv() {
  try {
    const resp = await fetch("env.json", { cache: "no-store" });
    if (resp.ok) env = await resp.json();
  } catch {}
}

function saved() {
  return { anthropicKey: store.get("anthropicKey"), geminiKey: store.get("geminiKey"), model: store.get("model") };
}

// the models the interpreter allows (llm.Models)
const MODELS = ["claude-opus-5", "gemini-4-hydrogen", "gemini-4-neon"];
const allowedModel = (m) => (MODELS.includes(m) ? m : "");

function settings() {
  const s = saved();
  return {
    anthropicKey: s.anthropicKey || env.anthropicKey || "",
    geminiKey: s.geminiKey || env.geminiKey || "",
    model: allowedModel(s.model) || allowedModel(env.model) || "",
  };
}

function renderModel() {
  const s = settings();
  const model = s.model || "claude-opus-5";
  const live = model.startsWith("gemini-") ? s.geminiKey : s.anthropicKey;
  $("model-label").textContent = live ? model : "Demo model";
  $("model-dot").classList.toggle("live", !!live);
}

$("model-btn").onclick = () => {
  const s = saved();
  $("anthropic-key").value = s.anthropicKey;
  $("gemini-key").value = s.geminiKey;
  $("default-model").value = settings().model || MODELS[0];
  $("anthropic-key").placeholder = env.anthropicKey ? "using ANTHROPIC_API_KEY" : "sk-ant-…";
  $("gemini-key").placeholder = env.geminiKey ? "using GEMINI_API_KEY" : "optional, for gemini-* models";
  $("settings").showModal();
};
$("settings").addEventListener("close", () => {
  if ($("settings").returnValue !== "save") return;
  store.set("anthropicKey", $("anthropic-key").value.trim());
  store.set("geminiKey", $("gemini-key").value.trim());
  store.set("model", $("default-model").value.trim());
  renderModel();
});

// ---------------------------------------------------------------- start

async function loadInterpreter() {
  const detail = $("loading-detail");
  const resp = await fetch("alang.wasm");
  if (!resp.ok) throw new Error(`alang.wasm: ${resp.status} ${resp.statusText}`);
  let bytes;
  if (resp.body) {
    const reader = resp.body.getReader();
    const chunks = [];
    let got = 0;
    for (;;) {
      const { done, value } = await reader.read();
      if (done) break;
      chunks.push(value);
      got += value.length;
      detail.textContent = `${(got / 1e6).toFixed(1)} MB`;
    }
    bytes = new Uint8Array(got);
    let off = 0;
    for (const c of chunks) {
      bytes.set(c, off);
      off += c.length;
    }
  } else {
    bytes = new Uint8Array(await resp.arrayBuffer());
  }
  detail.textContent = "starting…";
  const go = new Go();
  const { instance } = await WebAssembly.instantiate(bytes, go.importObject);
  go.run(instance);
}

async function start() {
  await loadEnv();
  renderModel();
  const m = /^#lesson=(\d+)/.exec(location.hash);
  if (location.hash === "#scratch") openLesson(-1);
  else if (m && lessons[m[1] - 1]) openLesson(m[1] - 1);
  else openLesson(Number(store.get("lesson", "0")) || 0);
  code.focus();

  try {
    await loadInterpreter();
    $("run-btn").disabled = false;
    $("loading").classList.add("gone");
  } catch (err) {
    $("loading-detail").textContent =
      location.protocol === "file:" ? "Open this page through a web server, for example: make playground-serve" : String(err);
  }
}

window.addEventListener("beforeunload", () => store.set("lesson", current >= 0 ? String(current) : ""));
start();
