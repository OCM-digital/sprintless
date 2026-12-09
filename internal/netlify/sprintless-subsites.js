// Sprintless subsites: lets this site hand paths to other Netlify sites.
//
// A subsite is a site of its own that is served under a path of this one,
// such as /podcast. Sprintless keeps the list of them in this site's blobs,
// and this function reads it: a request for a path on the list is fetched
// from the subsite, and every other request goes on to this site untouched.
//
// To make a site ready for subsites:
//   1. npm install @netlify/blobs
//   2. put this file in the repository as
//      netlify/edge-functions/sprintless-subsites.js
//   3. deploy the site
// It is done once. A subsite is added and removed in Sprintless after that,
// without a deploy of this site.

import { getStore } from "@netlify/blobs";

// The list is read at most this often, so a new subsite is there within a
// minute or so and most requests wait for nothing.
const KEEP = 30_000;

let routes = {};
let readAt = 0;

async function subsites() {
  if (Date.now() - readAt > KEEP) {
    readAt = Date.now();
    try {
      routes = (await getStore("sprintless").get("subsites", { type: "json" })) ?? {};
    } catch {
      // The list as it was last read is better than none.
    }
  }
  return routes;
}

export default async (request) => {
  try {
    const url = new URL(request.url);
    // Sprintless asks here whether the site is ready for subsites.
    if (url.pathname === "/.sprintless/subsites") {
      return Response.json({ sprintless: "subsites", version: 1 });
    }
    // A subsite owns everything under its path: /podcast and /podcast/...
    const target = (await subsites())["/" + url.pathname.split("/")[1]];
    if (typeof target !== "string") return;
    const to = new URL(url.pathname + url.search, target);
    // Where the subsite sends the visitor on to is for the visitor to follow.
    return await fetch(new Request(to, request), { redirect: "manual" });
  } catch {
    // Whatever goes wrong here, this site answers as if the function were not there.
    return;
  }
};

export const config = { path: "/*", onError: "bypass" };
