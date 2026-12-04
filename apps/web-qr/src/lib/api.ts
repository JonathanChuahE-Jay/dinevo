import { Api } from "@ros/api-client";

/** Guests have no login: no token is ever stored or sent. */
export const api = new Api("", { get: () => null, set: () => {} });
