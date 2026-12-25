// Exports the proptech-web mock data as JSON fixtures for `task seed` (db/seed/fixtures/*.json).
//
// Run with `task seed:export` (FE repo path in FE_DIR, default ../proptech-web). It imports the FE
// mock database, so the fixtures have the same shapes (the FE DTOs, the API contract) and values
// the FE was built against. The output is committed; re-run it when the FE mocks change.
//
// Add a dataset: one entry in `datasets` below, then a Go seeder in the owning module reads it.
import { mkdir, readdir, rm, writeFile } from "node:fs/promises";
import path from "node:path";
import { pathToFileURL } from "node:url";

const [feDir, outDir] = process.argv.slice(2);
if (!feDir || !outDir) {
  console.error("usage: tsx scripts/seed_export.mts <proptech-web dir> <output dir>");
  process.exit(2);
}

const fe = (file: string) => import(pathToFileURL(path.resolve(feDir, "src", file)).href);

const db = await fe("mocks/db.ts");
const { properties, pinnedPropertyIds } = await fe("data/properties.ts");
const { generatedListings } = await fe("data/generated-listings.ts");
const { newProjects } = await fe("data/projects.ts");
const { buildProjectListings } = await fe("data/project-details.ts");
const { advertisements } = await fe("data/ads.ts");
const { placesByLocation } = await fe("data/places.ts");
const { articles } = await fe("data/articles.ts");

type Slugged = { id: string; slug: string };

// Every listing the FE knows, closed ones included (they stay readable by slug).
const listingSlugs: string[] = [...properties, ...generatedListings, ...buildProjectListings(newProjects)].map(
  (p: Slugged) => p.slug,
);

/** Dataset name → value. Names become file names; keep them snake_case. */
const datasets: Record<string, unknown> = {
  // catalog (BE-13)
  listings: listingSlugs.map((slug) => db.getPropertyDetail(slug)),
  pinned_listings: pinnedPropertyIds,
  projects: newProjects.map((p: Slugged) => db.getProjectDetail(p.slug)),
  agents: db.agentSlugs().map((slug: string) => db.getAgentProfile(slug)),
  stations: db.queryStations().data,
  categories: db.queryCategories().data,
  // Landmarks per area id, with their distance from the area's station (no coordinates in the FE).
  places: placesByLocation,
  // content (BE-16)
  ads: advertisements,
  articles,
};

for (const [name, value] of Object.entries(datasets)) {
  if (Array.isArray(value) && value.some((v) => v === undefined)) {
    throw new Error(`dataset ${name}: an item resolved to undefined (FE mock changed?)`);
  }
}

// Rewrite the folder so a dataset removed here also disappears from the fixtures.
await mkdir(outDir, { recursive: true });
for (const file of await readdir(outDir)) {
  if (file.endsWith(".json")) await rm(path.join(outDir, file));
}
for (const [name, value] of Object.entries(datasets)) {
  await writeFile(path.join(outDir, `${name}.json`), JSON.stringify(value, null, 2) + "\n");
  const count = Array.isArray(value) ? value.length : Object.keys(value as object).length;
  console.log(`${name}.json  ${count}`);
}
