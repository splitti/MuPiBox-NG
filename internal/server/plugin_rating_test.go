package server

import (
    "context"
    "errors"
    "io"
    "net/http"
    "strings"
    "testing"
)

type ratingDoerFunc func(*http.Request)(*http.Response,error)
func (f ratingDoerFunc) Do(req *http.Request)(*http.Response,error){return f(req)}

func TestGlobalRatingReadNeedsNoDeviceIdentity(t *testing.T){
    old:=ratingClient
    t.Cleanup(func(){ratingClient=old})
    ratingClient=ratingDoerFunc(func(req *http.Request)(*http.Response,error){
        if req.Method!="GET"||req.URL.String()!=communityRatingsURL {t.Fatalf("unexpected totals request: %v",req)}
        if req.Body!=nil && req.ContentLength>0 {t.Fatal("read-only totals sent body")}
        return &http.Response{StatusCode:200,Body:io.NopCloser(strings.NewReader(`{"counts":{"community.mupi-run":12}}`))},nil
    })
    var counts ratingCounts
    if err:=ratingRemote(context.Background(),"GET",communityRatingsURL,nil,&counts);err!=nil{t.Fatal(err)}
    if counts.Counts["community.mupi-run"]!=12 {t.Fatalf("wrong global count: %+v",counts)}
}

func TestGlobalRatingRejectsUnavailableService(t *testing.T){
    old:=ratingClient
    t.Cleanup(func(){ratingClient=old})
    ratingClient=ratingDoerFunc(func(*http.Request)(*http.Response,error){
        return nil,errors.New("offline")
    })
    var counts ratingCounts
    if err:=ratingRemote(context.Background(),"GET",communityRatingsURL,nil,&counts);err==nil{
        t.Fatal("offline service must not be reported as zero votes")
    }
}
