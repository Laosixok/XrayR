// Run offline with Node 20+. --fixture writes a fresh public Go interop case.
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { createPublicKey, verify } from "node:crypto";
import { fileURLToPath } from "node:url";
import worker from "../release/cloudflare/ws-worker.mjs";

// Use the shipped setup helper, keeping the throwaway private key in memory.
const helper = fileURLToPath(new URL("../release/cloudflare/generate-key.mjs", import.meta.url));
const generated = execFileSync(process.execPath, [helper], { encoding: "utf8" });
const fields = Object.fromEntries(generated.trim().split("\n").map(line => line.split(" ")));
const raw = Buffer.from(fields.CloudflareWSPublicKey, "hex");
assert.equal(raw.length, 32);
const publicKey = createPublicKey({
  key: { kty: "OKP", crv: "Ed25519", x: raw.toString("base64url") },
  format: "jwk",
});
const standard = "http://node.example.com/api/v1";
const custom = "http://node.example.com:2082/api/v1";
const ip = "192.0.2.8";
const env = {
  XRAYR_WS_ENDPOINTS: "http://node.example.com:80/api/v1, " + custom,
  XRAYR_WS_PRIVATE_KEY: fields.XRAYR_WS_PRIVATE_KEY,
};
const proofHeader = "X-XrayR-WS-Proof";

// No network: capture the same-origin subrequest, and ensure the Worker
// returns the very same response (including the origin's upgraded socket).
async function forward(url, bindings = env, change = () => {}, method = "GET") {
  const request = new Request(url, { method, headers: {
    "Upgrade": "WebSocket",
    "Sec-WebSocket-Protocol": "aGU",
    "CF-Connecting-IP": ip,
    "X-Forwarded-For": "192.0.2.99",
    "X-Origin-Verify": "discard-over-http",
    [proofHeader]: "discard-over-http",
  } });
  change(request.headers);
  let calls = 0;
  let outbound;
  const response = { status: 101, webSocket: {} };
  globalThis.fetch = async (input, options) => {
    calls++;
    outbound = new Request(input, options);
    return response;
  };
  assert.equal(await worker.fetch(request, bindings), response);
  assert.equal(calls, 1);
  assert.equal(outbound.url, request.url);
  assert.equal(outbound.method, method);
  assert.equal(outbound.redirect, "manual");
  for (const [name, value] of request.headers) {
    if (url.startsWith("http:") && ["x-origin-verify", proofHeader.toLowerCase()].includes(name)) continue;
    assert.equal(outbound.headers.get(name), value);
  }
  if (url.startsWith("http:")) assert.equal(outbound.headers.has("X-Origin-Verify"), false);
  return outbound.headers.get(proofHeader);
}

async function signed(url, address = ip) {
  const proof = await forward(url, env, headers => headers.set("CF-Connecting-IP", address));
  assert.match(proof, /^v1\.\d{10}\.[a-f0-9]{32}\.[a-f0-9]{128}$/);
  const [, time, nonce, signature] = proof.split(".");
  assert.ok(Math.abs(Number(time) - Date.now() / 1000) < 5);
  const { host, pathname: path } = new URL(url);
  const data = Buffer.from(["xrayr-ws-v1", time, nonce, host, path, address].join("\n"));
  assert.ok(verify(null, data, publicKey, Buffer.from(signature, "hex")));
  return { publicKey: Buffer.from(publicKey.export({ format: "jwk" }).x, "base64url").toString("hex"),
    host, path, ip: address, proof };
}

const originalFetch = globalThis.fetch;
try {
  const fixture = await signed(custom);
  if (process.argv.includes("--fixture")) {
    console.log(JSON.stringify(fixture));
  } else {
    assert.notEqual(fixture.proof, (await signed(custom)).proof);
    await signed(standard);
    await signed(custom + "?ed=256", "2001:db8::8");
    assert.equal(await forward(custom, env, undefined, "POST"), null);
    for (const url of [standard + "/", custom + "2", "http://other.example.com/api/v1",
      "http://node.example.com:8080/api/v1", "http://node.example.com/API/v1"]) {
      assert.equal(await forward(url), null);
    }
    for (const change of [
      h => h.delete("Upgrade"), h => h.delete("CF-Connecting-IP"),
      h => h.append("CF-Connecting-IP", ip), h => h.set("CF-Connecting-IP", "2a06:98c0:3600::103"),
      h => h.set("CF-Worker", "example.org"),
    ]) assert.equal(await forward(custom, env, change), null);
    for (const bindings of [null, {}, { ...env, XRAYR_WS_PRIVATE_KEY: "invalid" },
      { ...env, XRAYR_WS_ENDPOINTS: {} },
      { ...env, XRAYR_WS_ENDPOINTS: "invalid," + custom + "?ed=256" }]) {
      assert.equal(await forward(custom, bindings), null);
    }
    await forward("https://node.example.com/api/v1");
    console.log("Cloudflare WS Worker checks passed: 80/2082, IPv4/IPv6, routing, headers and unsigned fallback.");
  }
} finally {
  globalThis.fetch = originalFetch;
}
