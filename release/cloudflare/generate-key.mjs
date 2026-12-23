// Run locally in a private terminal. Only the public key belongs on XrayR.
import { generateKeyPairSync } from "node:crypto";

const { publicKey, privateKey } = generateKeyPairSync("ed25519");
const der = privateKey.export({ type: "pkcs8", format: "der" });
const raw = Buffer.from(publicKey.export({ format: "jwk" }).x, "base64url");
console.log("XRAYR_WS_PRIVATE_KEY", der.toString("base64"));
console.log("CloudflareWSPublicKey", raw.toString("hex"));
