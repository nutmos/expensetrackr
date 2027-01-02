import { requestTracker } from "../../lib/request";

/** Shared by the balance pages: opening one drops what another still loads. */
export const visits = requestTracker();
