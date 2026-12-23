// Counts what a PostgreSQL server sends to the program, in total and per
// statement: hosted databases charge for it, and an idle program keeps asking.
//
//   bun scripts/postcc/database-traffic.ts <listen port> <server host:port>
//
// Point OPENPOST_DATABASE_URL at the listen port. A connection without TLS
// (sslmode=disable) is counted per statement; one with TLS only in total.
// GET http://127.0.0.1:<listen port + 1>/ gives the counts, /reset starts over.
import { connect, createServer } from "node:net";

const [listenPort, server] = process.argv.slice(2);
const [host, port] = server.split(":");

type Count = { times: number; bytes: number; rows: number };
let since = Date.now();
let total = { received: 0, sent: 0, connections: 0 };
let statements = new Map<string, Count>();

/** The same question with other values is the same statement. */
const shape = (query: string) =>
  query
    .replace(/'(?:[^']|'')*'/g, "?")
    .replace(/\b\d+(?:\.\d+)?\b/g, "?")
    .replace(/\?(?:\s*,\s*\?)+/g, "?…")
    .replace(/\s+/g, " ")
    .trim()
    .slice(0, 400);

/** Cuts a stream into protocol messages: a type byte, a length, the content. */
class Messages {
  private rest = Buffer.alloc(0);
  constructor(
    private started: boolean,
    private message: (type: string, body: Buffer, size: number) => void,
  ) {}
  push(chunk: Buffer) {
    this.rest = this.rest.length ? Buffer.concat([this.rest, chunk]) : chunk;
    for (;;) {
      const head = this.started ? 1 : 0;
      if (this.rest.length < head + 4) return;
      const size = head + this.rest.readInt32BE(head);
      if (this.rest.length < size) return;
      const type = this.started ? String.fromCharCode(this.rest[0]) : "startup";
      this.message(type, this.rest.subarray(head + 4, size), size);
      this.started = true;
      this.rest = this.rest.subarray(size);
    }
  }
}

const text = (body: Buffer, from = 0) => {
  const end = body.indexOf(0, from);
  return { value: body.toString("utf8", from, end), next: end + 1 };
};

createServer((app) => {
  total.connections++;
  const database = connect(Number(port), host);
  app.setNoDelay(true);
  database.setNoDelay(true);
  const prepared = new Map<string, string>();
  const asked: string[] = ["(connect)"];
  let current = "";
  let bytes = 0;
  let rows = 0;
  let secret = false;
  const questions = new Messages(false, (type, body) => {
    if (type === "startup" && body.length === 4) secret = true; // asks for TLS
    if (type === "Q") asked.push(text(body).value);
    if (type === "P") {
      const name = text(body);
      current = text(body, name.next).value;
      prepared.set(name.value, current);
    }
    if (type === "B") current = prepared.get(text(body, text(body).next).value) ?? "?";
    if (type === "S") {
      asked.push(current);
      current = "";
    }
  });
  const answers = new Messages(true, (type, _body, size) => {
    bytes += size;
    if (type === "D" || type === "d") rows++;
    if (type !== "Z") return;
    const key = shape(asked.shift() ?? "?");
    const count = statements.get(key) ?? { times: 0, bytes: 0, rows: 0 };
    count.times++;
    count.bytes += bytes;
    count.rows += rows;
    statements.set(key, count);
    bytes = rows = 0;
  });
  app.on("data", (chunk: Buffer) => {
    total.sent += chunk.length;
    if (!secret) questions.push(chunk);
  });
  database.on("data", (chunk: Buffer) => {
    total.received += chunk.length;
    if (!secret) answers.push(chunk);
  });
  app.pipe(database);
  database.pipe(app);
  for (const [one, other] of [
    [app, database],
    [database, app],
  ]) {
    one.on("error", () => other.destroy());
    one.on("close", () => other.destroy());
  }
}).listen(Number(listenPort), "127.0.0.1");

Bun.serve({
  port: Number(listenPort) + 1,
  hostname: "127.0.0.1",
  fetch(request) {
    const seconds = (Date.now() - since) / 1000;
    const answer = {
      seconds,
      ...total,
      gigabytesAMonth: ((total.received / seconds) * 30 * 86_400) / 1e9,
      statements: [...statements]
        .map(([statement, count]) => ({ statement, ...count }))
        .sort((a, b) => b.bytes - a.bytes),
    };
    if (new URL(request.url).pathname === "/reset") {
      since = Date.now();
      total = { received: 0, sent: 0, connections: 0 };
      statements = new Map();
    }
    return Response.json(answer);
  },
});
