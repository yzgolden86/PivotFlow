#!/usr/bin/env node
import { spawn } from "node:child_process";
import { mkdir, readFile, writeFile } from "node:fs/promises";
import { dirname, resolve } from "node:path";
import { pathToFileURL } from "node:url";
import { Readable } from "node:stream";
import process from "node:process";

function parseArgs(argv) {
  const result = {};
  for (let index = 0; index < argv.length; index += 1) {
    const name = argv[index];
    if (!name.startsWith("--")) {
      throw new Error(`unexpected argument: ${name}`);
    }
    const value = argv[index + 1];
    if (value === undefined || value.startsWith("--")) {
      throw new Error(`missing value for ${name}`);
    }
    result[name.slice(2)] = value;
    index += 1;
  }
  return result;
}

function required(args, name) {
  const value = args[name];
  if (typeof value !== "string" || value.trim() === "") {
    throw new Error(`missing required argument --${name}`);
  }
  return value;
}

async function readPackageVersion(adapterPath) {
  try {
    const packagePath = resolve(dirname(adapterPath), "..", "package.json");
    const packageJSON = JSON.parse(await readFile(packagePath, "utf8"));
    return typeof packageJSON.version === "string" ? packageJSON.version : "";
  } catch {
    return "";
  }
}

async function main() {
  const args = parseArgs(process.argv.slice(2));
  const outputPath = resolve(required(args, "output"));
  const cwd = resolve(required(args, "cwd"));
  const adapterPath = resolve(required(args, "codex-acp"));
  const sdkPath = resolve(required(args, "sdk"));
  const codexPath = resolve(required(args, "codex-path"));
  const codexHome = resolve(required(args, "codex-home"));
  const logDir = resolve(required(args, "log-dir"));
  const baseURL = required(args, "base-url");
  const apiKey = required(args, "api-key");
  const model = required(args, "model");
  const prompt = required(args, "prompt");
  const cancelAfterMS = Number(args["cancel-after-ms"] || "0");
  const permissionMode = args["permission-mode"] || "cancel";
  if (!Number.isFinite(cancelAfterMS) || cancelAfterMS < 0) {
    throw new Error("invalid --cancel-after-ms");
  }
  if (!["cancel", "approve"].includes(permissionMode)) {
    throw new Error("invalid --permission-mode");
  }

  await mkdir(dirname(outputPath), { recursive: true });
  await mkdir(codexHome, { recursive: true });
  await mkdir(logDir, { recursive: true });

  const result = {
    ok: false,
    adapterPath,
    adapterVersion: await readPackageVersion(adapterPath),
    sdkPath,
    codexPath,
    baseURL,
    brokerURL: process.env.ACP_BROKER_URL || "",
    model,
    prompt,
    authMethods: [],
    sessionId: "",
    currentModelId: "",
    text: "",
    stopReason: "",
    permissionRequests: [],
    permissionApproved: false,
    permissionSelectedOption: null,
    cancelRequested: false,
    stderr: "",
    error: "",
  };
  let child;
  let stderr = "";
  try {
    const acp = await import(pathToFileURL(sdkPath).href);
    const app = acp.client({ name: "pivotflow-l02-acp" });
    app.onRequest(acp.methods.client.session.requestPermission, ({ params }) => {
      const options = Array.isArray(params.options) ? params.options : [];
      result.permissionRequests.push({
        sessionId: params.sessionId,
        toolCallId: params.toolCall?.toolCallId ?? params.toolCall?.id ?? "",
        title: params.toolCall?.title ?? "",
        options: options.map((option) => ({
          optionId: option.optionId,
          kind: option.kind,
          name: option.name,
        })),
      });
      if (permissionMode === "approve") {
        const selected = options.find((option) => option.kind === "allow_once") ??
          options.find((option) => option.kind === "allow_always");
        if (selected) {
          result.permissionApproved = true;
          result.permissionSelectedOption = {
            optionId: selected.optionId,
            kind: selected.kind,
          };
          return { outcome: { outcome: "selected", optionId: selected.optionId } };
        }
      }
      return { outcome: { outcome: "cancelled" } };
    });
    child = spawn(process.execPath, [adapterPath], {
      cwd,
      env: {
        ...process.env,
        CODEX_PATH: codexPath,
        CODEX_HOME: codexHome,
        CODEX_CONFIG: JSON.stringify({ model }),
        NO_BROWSER: "1",
        APP_SERVER_LOGS: logDir,
      },
      stdio: ["pipe", "pipe", "pipe"],
      windowsHide: true,
    });
    child.stderr.setEncoding("utf8");
    child.stderr.on("data", (chunk) => {
      stderr += chunk;
    });
    child.on("error", (error) => {
      stderr += `spawn error: ${error.stack ?? error}\n`;
    });

    const output = new WritableStream({
      write(chunk) {
        if (!child.stdin.write(Buffer.from(chunk))) {
          return new Promise((resolveWrite) => child.stdin.once("drain", resolveWrite));
        }
      },
    });
    const stream = acp.ndJsonStream(output, Readable.toWeb(child.stdout));

    await app.connectWith(stream, async (ctx) => {
      const initialized = await ctx.request(acp.methods.agent.initialize, {
        protocolVersion: acp.PROTOCOL_VERSION,
        clientCapabilities: { auth: { _meta: { gateway: true } } },
        clientInfo: { name: "pivotflow-l02-acp", version: "1" },
      });
      result.authMethods = (initialized.authMethods ?? []).map((method) => ({
        id: method.id,
        name: method.name,
      }));
      if (!result.authMethods.some((method) => method.id === "gateway")) {
        throw new Error("gateway auth method was not advertised");
      }
      await ctx.request(acp.methods.agent.authenticate, {
        methodId: "gateway",
        _meta: {
          gateway: {
            baseUrl: baseURL,
            headers: { Authorization: `Bearer ${apiKey}` },
            providerName: "PivotFlow",
          },
        },
      });
      const session = await ctx.buildSession({ cwd, mcpServers: [] }).start();
      result.sessionId = session.sessionId;
      result.currentModelId = session.newSessionResponse.currentModelId ?? "";
      const promptPromise = session.prompt([{ type: "text", text: prompt }]);
      let cancelTimer;
      let cancelPromise;
      if (cancelAfterMS > 0) {
        cancelTimer = setTimeout(() => {
          result.cancelRequested = true;
          cancelPromise = ctx.notify(acp.methods.agent.session.cancel, {
            sessionId: session.sessionId,
          });
        }, cancelAfterMS);
      }
      result.text = (await session.readText()).trim();
      const response = await promptPromise;
      if (cancelTimer) {
        clearTimeout(cancelTimer);
      }
      if (cancelPromise) {
        await cancelPromise;
      }
      result.stopReason = response.stopReason ?? "";
      session.dispose();
    });
    result.ok = true;
    result.stderr = stderr.slice(-16000);
  } catch (error) {
    result.error = error?.stack ?? String(error);
    result.stderr = stderr.slice(-16000);
  } finally {
    if (child && child.exitCode === null) {
      child.stdin.end();
      child.kill();
      await new Promise((resolveExit) => {
        const timer = setTimeout(resolveExit, 5000);
        child.once("exit", () => {
          clearTimeout(timer);
          resolveExit();
        });
      });
    }
    await writeFile(outputPath, JSON.stringify(result, null, 2) + "\n", "utf8");
    process.stdout.write(JSON.stringify({ ok: result.ok, text: result.text, error: result.error }) + "\n");
    process.exit(result.ok ? 0 : 1);
  }
}

main().catch((error) => {
  process.stderr.write(`${error?.stack ?? error}\n`);
  process.exit(1);
});
