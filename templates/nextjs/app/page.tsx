// Where the pictures in public/ are: under BASE_PATH when the website is
// served under a path of another one.
const base = process.env.BASE_PATH ?? "";

// The front page of a project that has just been started: it says whose
// pipeline the website goes through, and that there is nothing here yet.
// Replace it with the website.
export default function Page() {
  return (
    <main style={{ minHeight: "100vh", display: "grid", placeItems: "center", padding: "2rem", textAlign: "center" }}>
      <div>
        <div style={{ display: "flex", alignItems: "center", justifyContent: "center", gap: "0.9rem" }}>
          <img src={`${base}/mark.png`} alt="" width={76} height={48} />
          <img src={`${base}/wordmark.png`} alt="Sprintless" width={227} height={48} />
        </div>
        <p style={{ margin: "0.9rem 0 0", color: "#6b6f75", fontSize: "1.1rem" }}>Gates, not sprints.</p>
        <h1 style={{ margin: "3rem 0 0", fontSize: "1.6rem", fontWeight: 600 }}>Brand new site, nothing more</h1>
      </div>
    </main>
  );
}
