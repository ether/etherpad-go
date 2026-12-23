package db

// SlidesAssetDB is an image of a presentation: Hash is the SHA-256 of Data
// in hex, which is how the deck names it.
type SlidesAssetDB struct {
	Hash string
	Mime string
	Data []byte
}
