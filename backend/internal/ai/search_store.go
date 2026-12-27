package ai

import (
	"context"
	"encoding/binary"
	"math"

	"bryfo/internal/dbx"

	"github.com/google/uuid"
)

// SearchStore abstracts dialect-specific full-text search and vector embedding storage/retrieval
// (PostgreSQL pg_trgm + pgvector/halfvec HNSW vs SQLite FTS5 trigram + float16 BLOB cosine scan).
type SearchStore interface {
	KeywordSearch(ctx context.Context, userID uuid.UUID, query string, allowedAccounts []uuid.UUID, limit int) ([]SearchHit, error)
	KeywordFallbackSearch(ctx context.Context, userID uuid.UUID, query string, allowedAccounts []uuid.UUID, limit int) ([]SearchHit, bool, error)
	VectorSearch(ctx context.Context, userID uuid.UUID, modelID, dim int, queryVec []float32, allowedAccounts []uuid.UUID, limit int) ([]SearchHit, error)
	UpsertEmbedding(ctx context.Context, userID, accountID, messageID uuid.UUID, modelID, chunkIndex int, chunkText string, vec []float32) error
	EnsureModelIndex(ctx context.Context, indexName string, dim, modelID int) error
	DropModelIndex(ctx context.Context, indexName string) error
}

func newSearchStore(db dbx.DB) SearchStore {
	if db == nil {
		return nil
	}
	if db.Dialect().IsSQLite() {
		return &sqliteSearchStore{db: db}
	}
	return &pgSearchStore{db: db}
}

// EncodeFloat16Vector encodes a float32 embedding vector as little-endian IEEE-754 binary16 bytes
// (~50% smaller storage and bandwidth on SQLite local databases with negligible cosine recall loss).
func EncodeFloat16Vector(vec []float32) []byte {
	out := make([]byte, len(vec)*2)
	for i, v := range vec {
		binary.LittleEndian.PutUint16(out[i*2:], float32ToFloat16(v))
	}
	return out
}

// DecodeFloat16Vector decodes a little-endian IEEE-754 binary16 blob back to float32 values.
func DecodeFloat16Vector(blob []byte) []float32 {
	n := len(blob) / 2
	out := make([]float32, n)
	for i := 0; i < n; i++ {
		out[i] = float16ToFloat32(binary.LittleEndian.Uint16(blob[i*2:]))
	}
	return out
}

// CosineSimilarityFloat16Blob computes cosine similarity between a float32 query vector
// (with precomputed L2 norm queryNorm) and a float16 little-endian vector blob with zero allocations.
func CosineSimilarityFloat16Blob(queryVec []float32, queryNorm float64, blob []byte) (float64, bool) {
	if queryNorm <= 0 || len(queryVec) == 0 || len(blob) != len(queryVec)*2 {
		return 0, false
	}
	var dot, vNormSq float64
	for i, q := range queryVec {
		v := float64(float16ToFloat32(binary.LittleEndian.Uint16(blob[i*2:])))
		dot += float64(q) * v
		vNormSq += v * v
	}
	if vNormSq <= 0 {
		return 0, false
	}
	return dot / (queryNorm * math.Sqrt(vNormSq)), true
}

func vectorL2Norm(vec []float32) float64 {
	var sum float64
	for _, v := range vec {
		f := float64(v)
		sum += f * f
	}
	return math.Sqrt(sum)
}

func float32ToFloat16(f float32) uint16 {
	bits := math.Float32bits(f)
	sign := uint16((bits >> 16) & 0x8000)
	exp := int((bits >> 23) & 0xff)
	mant := bits & 0x7fffff

	if exp == 0xff {
		if mant != 0 {
			// NaN -> 0 so corrupted inputs never poison cosine sums.
			return 0
		}
		// Clamp +/-Inf to max finite binary16 (65504).
		return sign | 0x7bff
	}

	halfExp := exp - 127 + 15
	if halfExp >= 31 {
		// Overflow -> clamp to max finite binary16.
		return sign | 0x7bff
	}
	if halfExp <= 0 {
		if halfExp < -10 {
			return sign
		}
		// Subnormal binary16.
		mant |= 0x800000
		shift := uint(14 - halfExp)
		halfMant := mant >> shift
		roundBit := (mant >> (shift - 1)) & 1
		if roundBit != 0 && ((mant&((1<<(shift-1))-1)) != 0 || (halfMant&1) != 0) {
			halfMant++
		}
		return sign | uint16(halfMant)
	}

	// Normal binary16 with round-to-nearest-even.
	halfMant := mant >> 13
	rem := mant & 0x1fff
	if rem > 0x1000 || (rem == 0x1000 && (halfMant&1) != 0) {
		halfMant++
		if halfMant == 0x400 {
			halfMant = 0
			halfExp++
			if halfExp >= 31 {
				return sign | 0x7bff
			}
		}
	}
	return sign | uint16(halfExp<<10) | uint16(halfMant)
}

func float16ToFloat32(h uint16) float32 {
	sign := uint32(h&0x8000) << 16
	exp := uint32((h >> 10) & 0x1f)
	mant := uint32(h & 0x03ff)

	switch exp {
	case 0:
		if mant == 0 {
			return math.Float32frombits(sign)
		}
		// Normalize subnormal binary16.
		exp32 := uint32(127 - 15 + 1)
		for (mant & 0x0400) == 0 {
			mant <<= 1
			exp32--
		}
		mant &= 0x03ff
		return math.Float32frombits(sign | (exp32 << 23) | (mant << 13))
	case 0x1f:
		if mant != 0 {
			return 0
		}
		return math.Float32frombits(sign | (0xff << 23))
	default:
		exp32 := exp + (127 - 15)
		return math.Float32frombits(sign | (exp32 << 23) | (mant << 13))
	}
}
