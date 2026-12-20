// Platform middleware: runs before static files, so "/" is handled here
// instead of being answered by the placeholder index.html.
import { handleGated } from './_sparkkeep_gate.js';

export async function middleware(context) {
  return handleGated(context.request, context.env);
}
