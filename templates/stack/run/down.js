// Stops the containers of this folder. `make up` does that itself when it is
// stopped; this is for when it was killed before it could.
import { stopServices } from "./services.js";

stopServices();
