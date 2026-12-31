#!/usr/bin/env node
// New migrations must sort after all history; why and how: scripts/qa/migration-versions-lib.mjs, docs/database/migrations.md.
//
//   pnpm db:migration next [name]   print the next version (dry run)
//   pnpm db:migration new <name>    create db/migrations/<version>_<name>.sql
//   pnpm db:migration check         new files must sort after the base (MIGRATION_BASE, else local/integration, origin/main, main,
//                                   else the verified baseline in migration-versions-lib.mjs)
//
// This file is only the command and always runs it: nothing asks at run time whether it is the entry, which
// Node before 22.18 cannot answer. Code that uses the tool imports ./migration-versions-lib.mjs, which runs nothing.
import { join } from "node:path"
import { DIR, allocate, checkName, checkTree, createMigration } from "./migration-versions-lib.mjs"

try {
  const [command, name] = process.argv.slice(2)
  const root = join(import.meta.dirname, "../..")
  const base = process.env.MIGRATION_BASE
  if (command === "next") {
    if (name) checkName(name)
    const next = allocate(root, base, new Date())
    console.log(`${next.version}  ${DIR}/${next.version}_${name ?? "<name>"}.sql  (dry run, base ${next.base})`)
  } else if (command === "new" && name) {
    console.log(createMigration(root, name, { base }))
  } else if (command === "check") {
    const result = checkTree(root, base)
    if (result.errors.length) {
      console.error(result.errors.join("\n"))
      process.exit(1)
    } else console.log(`migration order ok against ${result.base}`)
  } else {
    console.error("usage: pnpm db:migration next [name] | new <name> | check")
    process.exit(2)
  }
} catch (error) {
  console.error(error.message)
  process.exit(1)
}
