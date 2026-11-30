import { useLive } from "../api/queries";
import { repoURL } from "../lib/docs";
import { shortDay } from "../lib/format";

const hhmm = (d: Date) => d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", hour12: false });

/**
 * Says what the read-only copy is: a real Omnidelta's own screens, published
 * by its agent, with when this copy was made; nobody can change it from here.
 */
export function ReadOnlyBand() {
  const live = useLive("/live.json");
  const at = live.data?.at ? new Date(live.data.at) : undefined;
  return (
    <aside className="ro-band" aria-label="About this page">
      <p>
        <strong>A read-only copy of a real Omnidelta.</strong> Its agent publishes these screens from its Sprite
        {at ? `; this copy is from ${hhmm(at)} on ${shortDay(at)}` : ""}. Nothing here can be changed.
      </p>
      <p className="ro-band-links">
        <a href="/">What is Omnidelta?</a>
        <a href={`${repoURL}#install`}>Set up your own</a>
      </p>
    </aside>
  );
}
