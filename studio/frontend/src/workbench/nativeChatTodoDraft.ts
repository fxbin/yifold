import {line} from "./nativeCaptureFields";

const maxAnswerBytes = 131072;
const maxTitleBytes = 1024;
const maxLines = 12;

// A conservative UI filter for recognizable credential forms, not a complete
// secret detector. The ordinary native Todo preview independently applies its
// existing backend text/redaction contract to the user's eventual edited title.
function knownCredentialForm(value: string): boolean {
  if (/\bbearer\s+[a-z0-9._~+/=-]{8,}/iu.test(value) || /\bsk-[a-zA-Z0-9_-]{12,}/u.test(value) ||
      /\b(?:gh[pousr]_[a-z0-9]{16,}|github_pat_[a-z0-9_]{16,})/iu.test(value) ||
      /-----BEGIN [A-Z ]*PRIVATE KEY-----/iu.test(value) || /\[REDACTED\]/iu.test(value)) return true;
  const credentialKey = (key: string) => /token|secret|password|passwd|passphrase|api_key|apikey|credential|access_key|private_key|client_key|session_key|signing_key|license_key|_pat$/u
    .test(key.toLowerCase().replace(/-/gu, "_"));
  // Even short credential assignments are not offered as new Todo drafts.
  for (const match of value.matchAll(/\b([A-Za-z_][A-Za-z0-9_-]*)["']?\s*[:=：＝]\s*\S/gu)) {
    if (credentialKey(match[1])) return true;
  }
  // Also catch obvious human-readable credential labels with spaces/Chinese
  // punctuation, without claiming equivalence to the Go credential matcher.
  return /\b(?:api|access|private|client|session|signing|license) key["']?\s*[:=：＝]\s*\S/iu.test(value) ||
    /(?:密码|口令|密钥|访问令牌|访问凭据)["']?\s*[:=：＝]\s*\S/u.test(value);
}

export function nativeChatTodoDraftTitle(value: unknown): value is string {
  return line(value, maxTitleBytes) && !/[\u2028\u2029]/u.test(value) &&
    !Array.from(value).some(c => c.length === 1 && /[\ud800-\udfff]/u.test(c)) && !knownCredentialForm(value);
}

/**
 * Return the first distinct eligible literal visible LF lines, in original
 * order. No title transformation, inference, or task/permission classification.
 * Caller must use only its current verified completed ordinary answer; this
 * helper neither verifies the receipt nor reads or writes any record.
 * `limited` means other distinct eligible lines exist beyond these twelve,
 * never that an invalid/oversized answer or invalid line was truncated.
 */
export function nativeChatTodoDraftCandidates(answer: unknown): {lines: string[]; limited: boolean} {
  const lines: string[] = [];
  if (typeof answer !== "string" || answer.length > maxAnswerBytes || new TextEncoder().encode(answer).length > maxAnswerBytes) {
    return {lines, limited: false};
  }
  const seen = new Set<string>();
  for (const candidate of answer.split("\n")) {
    if (!nativeChatTodoDraftTitle(candidate) || seen.has(candidate)) continue;
    if (lines.length === maxLines) return {lines, limited: true};
    lines.push(candidate);
    seen.add(candidate);
  }
  return {lines, limited: false};
}
