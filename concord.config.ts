import type { ProjectConfig } from 'concord-sdlc/config';

export default {
  "memory": { "provider": "nmem", "spaceId": "default", "projectLabel": "concord-voices" },
  "testRoots": [
    "internal",
    "web/src",
    "web/tests",
    "update-worker/test"
  ],
  "sourceRoots": [
    "internal",
    "cmd",
    "scripts",
    "web/src",
    "update-worker/src"
  ],
  "memory": {
    "provider": "nmem",
    "spaceId": "default",
    "projectLabel": "concord-voices"
  }
} as const satisfies ProjectConfig;
