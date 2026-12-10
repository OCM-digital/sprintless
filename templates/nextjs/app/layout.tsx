import type { ReactNode } from "react";

export const metadata = { title: "Website" };

export default function Layout({ children }: { children: ReactNode }) {
  return (
    <html lang="en">
      <body style={{ fontFamily: "system-ui, sans-serif", margin: 0, background: "#f4f2ed", color: "#1a1b1d" }}>{children}</body>
    </html>
  );
}
