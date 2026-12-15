"use strict";

const childProcess = require("node:child_process");
const { EventEmitter } = require("node:events");
const net = require("node:net");
const path = require("node:path");
const { PassThrough } = require("node:stream");

const brokerAddress = process.env.ACP_BROKER_URL || "";
const brokerToken = process.env.ACP_BROKER_TOKEN || "";
const originalSpawn = childProcess.spawn;

function needsBroker(stdio) {
  if (stdio === undefined || stdio === null) {
    return true;
  }
  if (!Array.isArray(stdio)) {
    return false;
  }
  for (let index = 0; index < 3; index += 1) {
    const value = stdio[index];
    if (value === undefined || value === "pipe" || value === "overlapped") {
      return true;
    }
  }
  return false;
}

function encodeFrame(kind, payload) {
  const data = Buffer.isBuffer(payload) ? payload : Buffer.from(payload || "");
  const frame = Buffer.allocUnsafe(5 + data.length);
  frame[0] = kind.charCodeAt(0);
  frame.writeUInt32BE(data.length, 1);
  data.copy(frame, 5);
  return frame;
}

function brokerSpawn(command, args, options) {
  const child = new EventEmitter();
  const stdin = new PassThrough();
  const stdout = new PassThrough();
  const stderr = new PassThrough();
  child.stdin = stdin;
  child.stdout = stdout;
  child.stderr = stderr;
  child.pid = undefined;
  child.exitCode = null;
  child.signalCode = null;
  child.killed = false;
  child.spawnfile = command;
  child.spawnargs = [command].concat(args);

  let socket;
  let connected = false;
  let finished = false;
  let pending = [];
  let pendingEnd = false;
  let receiveBuffer = Buffer.alloc(0);

  const send = (kind, payload) => {
    if (!socket || socket.destroyed) {
      return false;
    }
    return socket.write(encodeFrame(kind, payload));
  };

  const finish = (code) => {
    if (finished) {
      return;
    }
    finished = true;
    child.exitCode = code;
    stdout.end();
    stderr.end();
    child.emit("exit", code, null);
    child.emit("close", code, null);
    if (socket && !socket.destroyed) {
      socket.end();
    }
  };

  const fail = (error) => {
    if (finished) {
      return;
    }
    if (child.listenerCount("error") > 0) {
      child.emit("error", error);
    }
    finish(1);
  };

  const handleFrame = (kind, payload) => {
    if (kind === "A") {
      try {
        const value = JSON.parse(payload.toString("utf8"));
        if (Number.isInteger(value.pid)) {
          child.pid = value.pid;
        }
      } catch {
        // Ignore malformed acknowledgements; the exit frame remains authoritative.
      }
      return;
    }
    if (kind === "O") {
      stdout.write(payload);
      return;
    }
    if (kind === "R") {
      stderr.write(payload);
      return;
    }
    if (kind === "E") {
      const code = payload.length >= 4 ? payload.readInt32BE(0) : 1;
      finish(code);
      return;
    }
    if (kind === "X") {
      fail(new Error(payload.toString("utf8") || "broker spawn failed"));
    }
  };

  const consume = (chunk) => {
    receiveBuffer = Buffer.concat([receiveBuffer, chunk]);
    while (receiveBuffer.length >= 5) {
      const size = receiveBuffer.readUInt32BE(1);
      if (receiveBuffer.length < 5 + size) {
        return;
      }
      const kind = String.fromCharCode(receiveBuffer[0]);
      const payload = receiveBuffer.subarray(5, 5 + size);
      receiveBuffer = receiveBuffer.subarray(5 + size);
      handleFrame(kind, payload);
    }
  };

  const flushPending = () => {
    while (pending.length > 0) {
      if (!send("I", pending[0])) {
        return;
      }
      pending.shift();
    }
    if (pendingEnd) {
      pendingEnd = false;
      send("C", Buffer.alloc(0));
    }
  };

  const separator = brokerAddress.lastIndexOf(":");
  if (separator <= 0) {
    setImmediate(() => fail(new Error(`invalid ACP broker address: ${brokerAddress}`)));
    return child;
  }
  const host = brokerAddress.slice(0, separator);
  const port = Number(brokerAddress.slice(separator + 1));
  socket = net.connect({ host, port }, () => {
    connected = true;
    const childEnv = { ...(options.env || process.env) };
    delete childEnv.ACP_BROKER_URL;
    delete childEnv.ACP_BROKER_TOKEN;
    const request = {
      token: brokerToken,
      command,
      args,
      cwd: path.resolve(options.cwd || process.cwd()),
      env: childEnv,
    };
    send("S", JSON.stringify(request));
    flushPending();
  });
  socket.on("data", consume);
  socket.on("drain", flushPending);
  socket.on("error", (error) => fail(error));
  socket.on("close", () => {
    if (!finished) {
      fail(new Error("ACP broker connection closed before child exit"));
    }
  });

  stdin.on("data", (chunk) => {
    if (connected) {
      send("I", chunk);
    } else {
      pending.push(chunk);
    }
  });
  stdin.on("end", () => {
    if (connected) {
      send("C", Buffer.alloc(0));
    } else {
      pendingEnd = true;
    }
  });

  child.kill = () => {
    child.killed = true;
    send("K", Buffer.alloc(0));
    return true;
  };
  return child;
}

if (brokerAddress && brokerToken) {
  childProcess.spawn = function spawn(command, args, options) {
    if (args && !Array.isArray(args)) {
      options = args;
      args = [];
    }
    args = args || [];
    options = options || {};
    if (!options.shell && needsBroker(options.stdio)) {
      return brokerSpawn(command, args, options);
    }
    return originalSpawn.call(childProcess, command, args, options);
  };
}
