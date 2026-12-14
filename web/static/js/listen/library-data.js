// The listener's library as the listening pages use it: which tracks they
// own, which can play now, and a way to play one in library order.
import { get } from "../api.js";
import * as player from "./player.js";

export const canListen = (me) => (me.features || []).includes("listen");
export const canBuy = (me) => (me.features || []).includes("buy");

export async function libraryData(me) {
  const items = await get("/me/library");
  const listen = canListen(me);
  const queue = listen ? items.filter((i) => i.key_state === "ready") : [];
  const byFile = new Map(items.map((i) => [i.file_id, i]));
  const playable = (fileID) => queue.some((i) => i.file_id === fileID);
  // playFile returns a click handler that plays the track, then the rest
  // of the library after it; null if it cannot play here.
  const playFile = (fileID) => playable(fileID)
    ? () => player.play(queue, queue.findIndex((i) => i.file_id === fileID))
    : null;
  return { items, queue, byFile, playFile, listen };
}
