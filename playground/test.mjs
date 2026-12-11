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

// Runs every lesson through the WebAssembly interpreter with the offline
// demo model and fails if any of them errors. Usage: node test.mjs
// (after `make playground-build`). Go's HTTP client needs the browser's fetch,
// so real models can't be tested here.

import { readFile } from "node:fs/promises";
import { lessons } from "./lessons.js";

const dir = new URL(".", import.meta.url);
await import(new URL("wasm_exec.js", dir));
const go = new globalThis.Go();
const { instance } = await WebAssembly.instantiate(
  await readFile(new URL("alang.wasm", dir)),
  go.importObject,
);
go.run(instance);

let failed = 0;
for (const lesson of lessons) {
  let out = "";
  const kinds = [];
  const run = globalThis.alang.run(lesson.code, {}, (e) => {
    if (e.type === "trace") kinds.push(e.kind);
    else out += e.text;
  });
  const timeout = new Promise((resolve) => setTimeout(() => resolve({ error: "timed out after 30s" }), 30000).unref());
  const res = await Promise.race([run, timeout]);
  if (res.error?.startsWith("timed out")) globalThis.alang.cancel();
  const bad = res.error || res.exit;
  if (bad) failed++;
  console.log(`${bad ? "FAIL" : "ok  "} ${lesson.title}`);
  if (bad || process.env.VERBOSE) {
    console.log(out.replace(/^/gm, "     | "));
    if (kinds.length) console.log("     trace:", kinds.join(" "));
    console.log("     =>", res.error ?? res.value);
  }
}
process.exit(failed ? 1 : 0);
