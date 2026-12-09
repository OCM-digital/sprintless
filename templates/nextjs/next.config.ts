import type { NextConfig } from "next";

// "standalone" makes the build carry everything it needs, so `make package`
// can ship it as one archive.
//
// BASE_PATH is set where the website is served under a path of another one,
// such as /podcast. Without it the website is at the root, as on your machine.
const config: NextConfig = { output: "standalone", basePath: process.env.BASE_PATH || undefined };

export default config;
