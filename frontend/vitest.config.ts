import { defineConfig } from "vitest/config";

// Unit tests of the pure logic in src/lib (formatting, ranking, file
// kinds, colour fitting, seeking). Node environment: no DOM, no network.
export default defineConfig({
  test: {
    environment: "node",
    include: ["src/**/*.test.ts"],
  },
});
