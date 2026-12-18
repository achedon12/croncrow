package api

// oNoFollow is 0 on Windows, which has no such flag: O_EXCL still refuses
// an existing link.
const oNoFollow = 0
