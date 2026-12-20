// Fallback catch-all edge function (used if a request is not handled by middleware.js).
import { handleGated } from '../_sparkkeep_gate.js';

export async function onRequest(context) {
  return handleGated(context.request, context.env);
}
