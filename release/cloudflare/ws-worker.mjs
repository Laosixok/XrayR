// Cloudflare Worker Route for an existing proxied HTTP origin. Use a modern
// compatibility date (>= 2024-09-02) and the default same-zone origin fetch.
const proofHeader = "X-XrayR-WS-Proof";
const hex = bytes => Array.from(bytes, b => b.toString(16).padStart(2, "0")).join("");

function allowed(url, endpoints) {
  // Ignore the client's query for matching, but preserve it when forwarding.
  // URL.host includes non-default ports and normalizes an explicit :80.
  if (typeof endpoints !== "string") return false;
  return endpoints.split(",").some(entry => {
    const value = entry.trim();
    if (!value.startsWith("http://") || /[?#\\]/.test(value)) return false;
    try {
      const target = new URL(value);
      return !target.username && !target.password &&
        target.host === url.host && target.pathname === url.pathname;
    } catch {
      return false;
    }
  });
}

async function sign(url, ip, privateKey) {
  const der = Uint8Array.from(atob(privateKey), c => c.charCodeAt(0));
  const key = await crypto.subtle.importKey("pkcs8", der, "Ed25519", false, ["sign"]);
  const time = String(Math.floor(Date.now() / 1000));
  const nonce = hex(crypto.getRandomValues(new Uint8Array(16)));
  const message = ["xrayr-ws-v1", time, nonce, url.host.toLowerCase(), url.pathname, ip].join("\n");
  const signature = await crypto.subtle.sign("Ed25519", key, new TextEncoder().encode(message));
  return ["v1", time, nonce, hex(new Uint8Array(signature))].join(".");
}

export default {
  async fetch(request, env) {
    const url = new URL(request.url);
    if (url.protocol !== "http:") return fetch(request, { redirect: "manual" });

    const headers = new Headers(request.headers);
    headers.delete(proofHeader);
    headers.delete("X-Origin-Verify"); // Never forward the WSS token over HTTP.
    const ip = headers.get("CF-Connecting-IP");
    if (request.method === "GET" && headers.get("Upgrade")?.toLowerCase() === "websocket" &&
        ip && /^[0-9a-f:.]{2,45}$/i.test(ip) && ip.toLowerCase() !== "2a06:98c0:3600::103" &&
        !headers.has("CF-Worker") && env?.XRAYR_WS_PRIVATE_KEY &&
        allowed(url, env.XRAYR_WS_ENDPOINTS)) {
      try {
        headers.set(proofHeader, await sign(url, ip, env.XRAYR_WS_PRIVATE_KEY));
      } catch {
        // Missing/invalid signing material must not take down existing clients.
        // Forward without a proof. XrayR will use the actual TCP peer instead.
      }
    }
    // Pass the original upgrade through. Do not terminate WS or follow redirects.
    return fetch(request, { headers, redirect: "manual" });
  },
};
