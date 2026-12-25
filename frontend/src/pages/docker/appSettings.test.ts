import { describe, expect, it } from "vitest";
import { onVolume } from "./appSettings";

describe("onVolume", () => {
  const vols = ["/srv/strata/data", "/srv/strata/ssd"];
  it("moves a folder to the chosen volume", () => {
    expect(onVolume("/srv/strata/data/apps/jellyfin/config", vols, "/srv/strata/ssd")).toBe("/srv/strata/ssd/apps/jellyfin/config");
  });
  it("keeps the folder without a choice or with an unknown volume", () => {
    expect(onVolume("/srv/strata/data/apps/x", vols, "")).toBe("/srv/strata/data/apps/x");
    expect(onVolume("/srv/strata/data/apps/x", vols, "/srv/strata/gone")).toBe("/srv/strata/data/apps/x");
  });
  it("keeps a folder outside the volumes", () => {
    expect(onVolume("/srv/strata/apps/x", vols, "/srv/strata/ssd")).toBe("/srv/strata/apps/x");
    expect(onVolume("/srv/strata/database/x", vols, "/srv/strata/ssd")).toBe("/srv/strata/database/x");
  });
});
