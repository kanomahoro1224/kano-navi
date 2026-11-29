import path from "node:path"
import { createServer } from "vite"

/** Loads modules through Vite, so the `@/` imports of the views resolve. */
export async function withVite(
  run: (load: (id: string) => Promise<any>) => unknown,
) {
  const vite = await createServer({
    configFile: false,
    envDir: false,
    server: { middlewareMode: true, watch: null, ws: false },
    optimizeDeps: { noDiscovery: true, include: [] },
    resolve: { alias: { "@": path.resolve("src") } },
  })
  try {
    await run((id) => vite.ssrLoadModule(id))
  } finally {
    await vite.close()
  }
}
