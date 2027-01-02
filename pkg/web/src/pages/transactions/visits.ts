import { requestTracker } from "../../lib/request";

/** Shared by the list and the form: opening one drops what the other still loads. */
export const visits = requestTracker();
