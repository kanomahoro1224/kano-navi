import { createHash } from "node:crypto"
import fs from "node:fs/promises"
import path from "node:path"
import { fileURLToPath } from "node:url"

/*
 * Packs a packaged collection's files, or their copies in the variant cache,
 * into a reproducible tar for instances that install them instead of
 * packaging or running the variants command. The same files always give the
 * same bytes: paths are sorted, and every entry has the same time, owner and
 * mode, so an unchanged checksum means the archive need not be replaced.
 */

const projectRoot = path.resolve(
  path.dirname(fileURLToPath(import.meta.url)),
  "..",
)

type Catalog = { name: string }[]

async function readCatalog(relative: string) {
  return JSON.parse(
    await fs.readFile(path.join(projectRoot, relative), "utf8"),
  ) as Catalog
}

async function uploadCovers() {
  const uploads = JSON.parse(
    await fs.readFile(path.join(projectRoot, "src/works/uploads.json"), "utf8"),
  ) as { cover?: { media: string } }[]
  return new Set(uploads.flatMap((upload) => upload.cover?.media ?? []))
}

/** The originals of each collection archive, as paths below the data root. */
const collections: Record<string, () => Promise<string[]>> = {
  "lineblog-media": async () =>
    (await readCatalog("src/lineblog/media-catalog.json")).map(
      (item) => `data/lineblog/${item.name}`,
    ),
  "journey-media": async () =>
    (await readCatalog("src/history/media-catalog.json")).map(
      (item) => `data/journey/${item.name}`,
    ),
  // Release covers and bonus images; the upload covers have their own archive.
  "works-media": async () => {
    const uploads = await uploadCovers()
    return (await readCatalog("src/works/media-catalog.json"))
      .filter((item) => !uploads.has(item.name))
      .map((item) => `data/works/${item.name}`)
  },
  "works-uploads": async () =>
    [...(await uploadCovers())].map((name) => `data/works/${name}`),
}

/** The copies archive of each collection archive. */
const copiesArchives: Record<string, string> = {
  "lineblog-variants": "lineblog-media",
  "journey-variants": "journey-media",
  "works-variants": "works-media",
  "works-uploads-variants": "works-uploads",
}

/** The archive names this script packs. */
export const archiveNames = [
  ...Object.keys(collections),
  ...Object.keys(copiesArchives),
]

/** The collection an archive name draws on, and whether it packs copies. */
function archiveSource(name: string) {
  if (Object.hasOwn(collections, name))
    return { collection: name, copies: false }
  if (Object.hasOwn(copiesArchives, name))
    return { collection: copiesArchives[name], copies: true }
  return undefined
}

const VARIANTS = "data/cache/variants"

/**
 * The variant cache's copies of the originals: every file named by an
 * image's full SHA-256 in its two-digit directory. An image without copies
 * stops packing, as the cache is not finished.
 */
async function copiesOf(originals: string[], root: string, cache: string) {
  const out: string[] = []
  for (const original of originals) {
    if (!/\.(?:jpg|png)$/u.test(original)) continue
    const bytes = await fs.readFile(path.join(root, original))
    const hash = createHash("sha256").update(bytes).digest("hex")
    const dir = `${VARIANTS}/${hash.slice(0, 2)}`
    const names = await fs.readdir(path.join(cache, dir)).catch(() => [])
    const copies = names.filter((name) => name.startsWith(`${hash}-`))
    if (!copies.length) throw new Error(`No copies of ${original}`)
    out.push(...copies.map((name) => `${dir}/${name}`))
  }
  return out
}

const BLOCK = 512

function field(header: Buffer, offset: number, length: number, value: string) {
  const bytes = Buffer.from(value, "utf8")
  if (bytes.length > length)
    throw new Error(`Too long for a tar header: ${value}`)
  bytes.copy(header, offset)
}

function octal(header: Buffer, offset: number, length: number, value: number) {
  field(
    header,
    offset,
    length,
    `${value.toString(8).padStart(length - 1, "0")}\0`,
  )
}

/** A ustar header with a fixed time, owner and mode. */
export function tarHeader(name: string, size: number, mtime: number) {
  const header = Buffer.alloc(BLOCK)
  let prefix = ""
  let base = name
  if (Buffer.byteLength(name) > 100) {
    const cut = name.lastIndexOf("/", 155)
    prefix = name.slice(0, cut)
    base = name.slice(cut + 1)
  }
  field(header, 0, 100, base)
  octal(header, 100, 8, 0o644)
  octal(header, 108, 8, 0)
  octal(header, 116, 8, 0)
  octal(header, 124, 12, size)
  octal(header, 136, 12, mtime)
  header.fill(" ", 148, 156)
  field(header, 156, 1, "0")
  field(header, 257, 6, "ustar\0")
  field(header, 263, 2, "00")
  field(header, 345, 155, prefix)
  let sum = 0
  for (const byte of header) sum += byte
  field(header, 148, 8, `${sum.toString(8).padStart(6, "0")}\0 `)
  return header
}

/**
 * Writes a tar of the files at paths below root, sorted by path, and returns
 * its SHA-256. Every path must be a regular file inside root.
 */
export async function writeArchive(
  root: string,
  paths: string[],
  out: string,
  mtime = 0,
) {
  const sorted = [...new Set(paths)].sort()
  const hash = createHash("sha256")
  const handle = await fs.open(`${out}.staged`, "w")
  try {
    const write = async (chunk: Buffer) => {
      hash.update(chunk)
      await handle.write(chunk)
    }
    for (const relative of sorted) {
      if (path.isAbsolute(relative) || relative.split("/").includes(".."))
        throw new Error(`Not a path inside the root: ${relative}`)
      const file = path.join(root, relative)
      const info = await fs.lstat(file)
      if (!info.isFile()) throw new Error(`Not a regular file: ${relative}`)
      const bytes = await fs.readFile(file)
      await write(tarHeader(relative, bytes.length, mtime))
      await write(bytes)
      const pad = (BLOCK - (bytes.length % BLOCK)) % BLOCK
      if (pad) await write(Buffer.alloc(pad))
    }
    await write(Buffer.alloc(BLOCK * 2))
  } finally {
    await handle.close()
  }
  await fs.rename(`${out}.staged`, out)
  return hash.digest("hex")
}

/**
 * Packs one archive into outDir as <name>.tar with <name>.tar.sha256 beside
 * it, in sha256sum's binary format. root holds the originals' data/, and cache
 * the data/cache/variants/ of a copies archive.
 */
export async function packArchive(
  name: string,
  {
    root = projectRoot,
    cache = root,
    outDir = ".",
  }: { root?: string; cache?: string; outDir?: string } = {},
) {
  const source = archiveSource(name)
  if (!source) throw new Error(`Unknown archive: ${name}`)
  const originals = await collections[source.collection]()
  const paths = source.copies
    ? await copiesOf(originals, root, cache)
    : originals
  await fs.mkdir(outDir, { recursive: true })
  const tar = path.join(outDir, `${name}.tar`)
  const hash = await writeArchive(source.copies ? cache : root, paths, tar)
  await fs.writeFile(`${tar}.sha256`, `${hash} *${name}.tar\n`)
  return { files: paths.length, hash, tar }
}

function option(args: string[], flag: string) {
  const index = args.indexOf(flag)
  if (index < 0) return undefined
  const value = args[index + 1]
  if (!value || value.startsWith("--")) throw new Error(`${flag} needs a value`)
  args.splice(index, 2)
  return path.resolve(value)
}

if (
  process.argv[1] &&
  path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)
) {
  const args = process.argv.slice(2)
  try {
    const outDir = option(args, "--out-dir")
    const root = option(args, "--root")
    const cache = option(args, "--cache")
    if (!args.length || args.some((name) => !archiveSource(name)))
      throw new Error(
        `Usage: npm run archive:pack -- <${archiveNames.join("|")}>... [--out-dir <dir>] [--root <dir>] [--cache <dir>]`,
      )
    for (const name of args) {
      const result = await packArchive(name, { root, cache, outDir })
      console.log(`${name}.tar: ${result.files} files, sha256 ${result.hash}`)
    }
  } catch (error) {
    console.error(error instanceof Error ? error.message : String(error))
    process.exitCode = 1
  }
}
