import {describe, expect, it} from "vitest";
import {nativeChatTodoDraftCandidates, nativeChatTodoDraftTitle} from "./nativeChatTodoDraft";

describe("nativeChatTodoDraftCandidates", () => {
  it("keeps exact original visible lines and prefix punctuation, not an inferred plan", () => {
    const values = ['1. 准备 "旧书" \\ 新海报 🧭', "明天再想", "- 询问志愿人员（不是自动执行）", "普通说明文字"];
    const response = ["", values[0], "  带缩进，不修整", values[1], values[0], values[2], values[3], " ", "末尾有空白 ", ""].join("\n");
    expect(nativeChatTodoDraftCandidates(response)).toEqual({lines:values, limited:false});
    expect(values.every(nativeChatTodoDraftTitle)).toBe(true);
  });

  it("deduplicates exact text only and reports a true eligible output cap", () => {
    const first = Array.from({length:12}, (_,i)=>`原文第 ${i+1} 行`);
    expect(nativeChatTodoDraftCandidates([...first, first[0], "", "带空白 ", "汉".repeat(342)].join("\n"))).toEqual({lines:first, limited:false});
    expect(nativeChatTodoDraftCandidates([...first, first[1], "追加原文", "后续原文"].join("\n"))).toEqual({lines:first, limited:true});
    expect(nativeChatTodoDraftCandidates("同一原文\n同一原文。\n同一原文")).toEqual({lines:["同一原文","同一原文。"], limited:false});
  });

  it("rejects an oversized whole answer instead of truncating it to the first title", () => {
    expect(nativeChatTodoDraftCandidates("安全原行\n"+"汉".repeat(43691))).toEqual({lines:[],limited:false});
    expect(nativeChatTodoDraftCandidates("A".repeat(131073))).toEqual({lines:[],limited:false});
    // Exactly 131072 bytes is accepted as a bounded source; its overlong
    // second line is excluded, without transforming another exact line.
    expect(nativeChatTodoDraftCandidates("A\n"+"汉".repeat(43690))).toEqual({lines:["A"],limited:false});
    for (const v of [undefined,null,100,{},[]]) expect(nativeChatTodoDraftCandidates(v)).toEqual({lines:[],limited:false});
  });

  it.each(["one\tsecond", "one\rsecond", "one\u0000", "one\u0085", "one\u061c", "one\u202e", "one\u2069", "one\u2028second", "one\u2029second", "one\ud800", "one\udfff", " leading", "trailing ", "", " "])("never trims or copies unsafe line %j", value => {
    expect(nativeChatTodoDraftTitle(value)).toBe(false);
    expect(nativeChatTodoDraftCandidates(`允许\n${value}\n仍允许`)).toEqual({lines:["允许","仍允许"],limited:false});
  });

  it.each([
    "Bearer abcdefghijklmnop", "sk-syntheticfixture01234", "DB_PASSWORD=short", '"API_KEY":"demo-only"',
    "client-secret: abc", "GITHUB_PAT=sample", "here ghp_dummy01234567890123456789", "github_pat_fixture01234567890123456789",
    "-----BEGIN OPENSSH PRIVATE KEY-----", "密码：仅合成例", "api key: demo", "access_key=example", "\"private_key\": \"example\"", "[REDACTED]",
  ])("omits recognized credential-like synthetic forms %j", value => {
    expect(nativeChatTodoDraftTitle(value)).toBe(false);
    expect(nativeChatTodoDraftCandidates(`阅读说明\n${value}`)).toEqual({lines:["阅读说明"],limited:false});
  });

  it("preserves ordinary prose and unrelated key/author labels", () => {
    const lines=["请说明如何安全管理密码", "token 用量要低", "PRIMARY_KEY=123", "AUTHOR: 编辑人员", "PATH=project"];
    expect(nativeChatTodoDraftCandidates(lines.join("\n"))).toEqual({lines,limited:false});
  });

  it("enforces each title's exact UTF-8 byte limit without prefix truncation", () => {
    const limit = "汉".repeat(341)+"x";
    const emojiLimit = "🧭".repeat(256);
    expect(nativeChatTodoDraftTitle(limit)).toBe(true);
    expect(nativeChatTodoDraftTitle(emojiLimit)).toBe(true);
    expect(nativeChatTodoDraftTitle("汉".repeat(342))).toBe(false);
    expect(nativeChatTodoDraftTitle(emojiLimit+"x")).toBe(false);
    expect(nativeChatTodoDraftTitle("one\nsecond")).toBe(false);
    expect(nativeChatTodoDraftCandidates([limit,"汉".repeat(342),emojiLimit,emojiLimit+"x"].join("\n"))).toEqual({lines:[limit,emojiLimit],limited:false});
  });
});
