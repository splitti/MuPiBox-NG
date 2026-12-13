package store

import (
    "path/filepath"
    "testing"
)

func TestGlobalRatingsAreSeparateFromLegacyAndCreateIdentityOnlyOnClick(t *testing.T) {
    filename:=filepath.Join(t.TempDir(),"mupibox.db")
    s,err:=Open(filename);if err!=nil {t.Fatal(err)}
    if _,err=s.SetCatalogLike("community.mupi-run",true);err!=nil{t.Fatal(err)}
    votes,err:=s.LoadGlobalCatalogRatings()
    if err!=nil||len(votes)!=0{t.Fatalf("local favorites must not auto-upload: %v %v",votes,err)}
    token,found,err:=s.GetGlobalRatingToken()
    if err!=nil||found||token!=""{t.Fatalf("identity created before opt-in: %q %v %v",token,found,err)}
    token,err=s.GetOrCreateGlobalRatingToken()
    if err!=nil||len(token)!=64{t.Fatalf("could not create 256-bit token: %v",err)}
    again,err:=s.GetOrCreateGlobalRatingToken()
    if err!=nil||again!=token{t.Fatalf("identity changed without reset: %v",err)}
    if votes,err=s.SetGlobalCatalogRating("community.mupi-run",true);err!=nil||!votes["community.mupi-run"]{
        t.Fatalf("remote-confirmed like not saved: %v %v",votes,err)
    }
    if err=s.Close();err!=nil{t.Fatal(err)}
    s,err=Open(filename);if err!=nil{t.Fatal(err)}
    defer s.Close()
    stored,found,err:=s.GetGlobalRatingToken()
    if err!=nil||!found||stored!=token{t.Fatalf("identity lost during update: %v",err)}
    votes,err=s.LoadGlobalCatalogRatings()
    if err!=nil||!votes["community.mupi-run"]{t.Fatalf("vote lost during update: %v",err)}
    if err=s.ClearGlobalCatalogRatings();err!=nil{t.Fatal(err)}
    votes,err=s.LoadGlobalCatalogRatings()
    if err!=nil||len(votes)!=0{t.Fatalf("erase left votes: %v",err)}
    _,found,err=s.GetGlobalRatingToken()
    if err!=nil||found{t.Fatalf("erase left installation identity: %v",err)}
    newToken,err:=s.GetOrCreateGlobalRatingToken()
    if err!=nil||newToken==token{t.Fatalf("new opt-in must generate a fresh token: %v",err)}
}

func TestGlobalRatingsRejectBadAppIDs(t *testing.T) {
    s,err:=Open(filepath.Join(t.TempDir(),"mupibox.db"));if err!=nil{t.Fatal(err)}
    defer s.Close()
    for _,id:=range []string{"../etc/passwd","evil","community.bad/id",""}{
        if _,err:=s.SetGlobalCatalogRating(id,true);err==nil{t.Fatalf("accepted app ID %q",id)}
    }
}
