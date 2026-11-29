import assert from "node:assert/strict"
import fs from "node:fs/promises"
import os from "node:os"
import path from "node:path"
import test from "node:test"

import { tarHeader, writeArchive } from "../scripts/pack-archive.ts"

async function withRoot(run: (root: string) => Promise<void>) {
  const root = await fs.mkdtemp(path.join(os.tmpdir(), "kano-pack-test-"))
  try {
    await run(root)
  } finally {
    await fs.rm(root, { recursive: true, force: true })
  }
}

async function put(root: string, relative: string, content: string) {
  await fs.mkdir(path.dirname(path.join(root, relative)), { recursive: true })
  await fs.writeFile(path.join(root, relative), content)
}

/** The entry names of a ustar archive, in order. */
function entries(tar: Buffer) {
  const names: string[] = []
  for (let offset = 0; tar[offset];) {
    const header = tar.subarray(offset, offset + 512)
    const text = (start: number, length: number) =>
      header
        .subarray(start, start + length)
        .toString("utf8")
        .replace(/\0.*$/su, "")
    const prefix = text(345, 155)
    names.push(prefix ? `${prefix}/${text(0, 100)}` : text(0, 100))
    const size = Number.parseInt(text(124, 12), 8)
    offset += 512 + Math.ceil(size / 512) * 512
  }
  return names
}

test("the same files pack to the same bytes, whatever their times or order", async () => {
  await withRoot(async (root) => {
    await put(root, "data/works/b.jpg", "bb")
    await put(root, "data/works/a.jpg", "a")
    const first = await writeArchive(
      root,
      ["data/works/b.jpg", "data/works/a.jpg"],
      path.join(root, "one.tar"),
    )
    await fs.utimes(path.join(root, "data/works/a.jpg"), 1_000_000, 1_000_000)
    const second = await writeArchive(
      root,
      ["data/works/a.jpg", "data/works/b.jpg"],
      path.join(root, "two.tar"),
    )
    assert.equal(first, second)
    const tar = await fs.readFile(path.join(root, "one.tar"))
    assert.deepEqual(await fs.readFile(path.join(root, "two.tar")), tar)
    assert.deepEqual(entries(tar), ["data/works/a.jpg", "data/works/b.jpg"])
    // Two entries of one block each and the two closing blocks.
    assert.equal(tar.length, 512 * 6)
  })
})

test("a header carries a valid checksum and splits a long path at a slash", () => {
  const name = `data/cache/variants/00/${"0".repeat(64)}/${"a".repeat(60)}.jpg`
  const header = tarHeader(name, 3, 0)
  const stored = Number.parseInt(header.subarray(148, 154).toString(), 8)
  const blank = Buffer.from(header)
  blank.fill(" ", 148, 156)
  assert.equal(
    stored,
    blank.reduce((sum, byte) => sum + byte, 0),
  )
  assert.equal(header.subarray(257, 263).toString(), "ustar\0")
  assert.deepEqual(entries(Buffer.concat([header, Buffer.alloc(1024)])), [name])
})

test("only regular files inside the root are packed", async () => {
  await withRoot(async (root) => {
    await put(root, "data/works/a.jpg", "a")
    const out = path.join(root, "out.tar")
    await assert.rejects(
      writeArchive(root, ["../a.jpg"], out),
      /inside the root/u,
    )
    await assert.rejects(
      writeArchive(root, ["data/works"], out),
      /regular file/u,
    )
    await assert.rejects(writeArchive(root, ["data/works/none.jpg"], out))
  })
})
