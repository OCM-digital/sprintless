// Runs the API on PORT, on this machine only: the door is what others reach.
// run/up.js starts it, with the database brought up to date first.
import pg from "pg";
import { createApi } from "./app.js";

const pool = new pg.Pool({ connectionString: process.env.DATABASE_URL });
createApi(pool).listen(Number(process.env.PORT), "127.0.0.1", () => console.log("The API is listening"));
