import { createContext, useContext } from "react";

/**
 * Whether the page is the public view: read only, with no links into the
 * app, and the person it works for named as the owner rather than you.
 */
export const PublicView = createContext(false);

export const usePublicView = () => useContext(PublicView);
