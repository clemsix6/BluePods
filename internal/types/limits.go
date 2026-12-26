package types

// MaxObjectContent is the largest content an object may hold, in bytes. The storage
// fee is a flat rate priced for an object of that size, and an object must stay small
// enough to travel inside a transaction.
const MaxObjectContent = 4096
