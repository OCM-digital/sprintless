import type { NextConfig } from "next";

// "standalone" makes the build carry everything it needs, so `make package`
// can ship it as one archive.
const config: NextConfig = { output: "standalone" };

export default config;
