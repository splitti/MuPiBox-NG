package store

import (
    "crypto/rand"
    "database/sql"
    "encoding/hex"
    "encoding/json"
    "errors"
    "fmt"
    "regexp"
    "sync"
    "time"
)

// Only successful server-confirmed votes are cached here for the UI.
// Previous local favourites are deliberately NOT imported or sent remotely.
const globalCatalogRatingsKey = "community_app_global_ratings_v1"
var globalCatalogRatingsMu sync.Mutex
var globalCatalogRatingID = regexp.MustCompile(`^(community|official)\.[a-z0-9]+(?:[.-][a-z0-9]+)*$`)

func (s *Store) loadGlobalCatalogRatings() (map[string]bool, error) {
    var raw string
    err := s.db.QueryRow("SELECT value FROM settings WHERE key=?", globalCatalogRatingsKey).Scan(&raw)
    if errors.Is(err, sql.ErrNoRows) { return map[string]bool{}, nil }
    if err != nil { return nil, err }
    if len(raw)>64*1024 { return nil, errors.New("global ratings state too large") }
    votes := map[string]bool{}
    if err := json.Unmarshal([]byte(raw), &votes); err != nil { return nil, fmt.Errorf("invalid global ratings state: %w",err) }
    if votes==nil { votes=map[string]bool{} }
    for id, liked := range votes {
        if !liked || !globalCatalogRatingID.MatchString(id) { delete(votes,id) }
    }
    return votes,nil
}

func (s *Store) LoadGlobalCatalogRatings() (map[string]bool,error) {
    globalCatalogRatingsMu.Lock()
    defer globalCatalogRatingsMu.Unlock()
    return s.loadGlobalCatalogRatings()
}

func (s *Store) saveGlobalCatalogRatings(votes map[string]bool) error {
    raw,err:=json.Marshal(votes)
    if err!=nil {return err}
    if len(raw)>64*1024 {return errors.New("too many global ratings")}
    _,err=s.db.Exec(`INSERT INTO settings(key,value,updated_at) VALUES(?,?,?)
ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=excluded.updated_at`,
        globalCatalogRatingsKey,string(raw),time.Now().UTC().Format(time.RFC3339Nano))
    return err
}

// Never record a vote locally before the remote server confirms success.
func (s *Store) SetGlobalCatalogRating(id string,liked bool)(map[string]bool,error){
    if len(id)>128 || !globalCatalogRatingID.MatchString(id) { return nil,errors.New("invalid catalog app ID") }
    globalCatalogRatingsMu.Lock()
    defer globalCatalogRatingsMu.Unlock()
    votes,err:=s.loadGlobalCatalogRatings()
    if err!=nil{return nil,err}
    if liked { votes[id]=true } else { delete(votes,id) }
    if err=s.saveGlobalCatalogRatings(votes);err!=nil{return nil,err}
    return votes,nil
}

// Called after the server erased all pseudonymous votes for this installation.
func (s *Store) ClearGlobalCatalogRatings() error {
    globalCatalogRatingsMu.Lock()
    defer globalCatalogRatingsMu.Unlock()
    if err:=s.saveGlobalCatalogRatings(map[string]bool{});err!=nil{return err}
    _,err:=s.db.Exec("DELETE FROM settings WHERE key=?",globalRatingTokenKey)
    return err
}

const globalRatingTokenKey = "community_app_global_rating_token_v1"
var validGlobalRatingToken = regexp.MustCompile(`^[0-9a-f]{64}$`)

// Reading the local token never transmits it; the API must never call this
// from a GET request. No hardware ID or device fingerprint is involved.
func (s *Store) GetGlobalRatingToken()(string,bool,error){
    var token string
    err:=s.db.QueryRow("SELECT value FROM settings WHERE key=?",globalRatingTokenKey).Scan(&token)
    if errors.Is(err,sql.ErrNoRows){return "",false,nil}
    if err!=nil{return "",false,err}
    if !validGlobalRatingToken.MatchString(token){return "",false,errors.New("invalid rating identity")}
    return token,true,nil
}

func (s *Store) GetOrCreateGlobalRatingToken()(string,error){
    globalCatalogRatingsMu.Lock()
    defer globalCatalogRatingsMu.Unlock()
    if token,exists,err:=s.GetGlobalRatingToken();err!=nil{return "",err}else if exists{return token,nil}
    buf:=make([]byte,32)
    if _,err:=rand.Read(buf);err!=nil{return "",err}
    token:=hex.EncodeToString(buf)
    _,err:=s.db.Exec("INSERT OR IGNORE INTO settings(key,value,updated_at) VALUES(?,?,?)",
        globalRatingTokenKey,token,time.Now().UTC().Format(time.RFC3339Nano))
    if err!=nil{return "",err}
    value,_,err:=s.GetGlobalRatingToken()
    return value,err
}
