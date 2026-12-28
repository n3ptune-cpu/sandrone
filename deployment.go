package main

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
)

var deploymentLabel = "Local"
var controllerHost = "192.0.2.19"
var hostnamePattern = regexp.MustCompile(`^[a-zA-Z0-9](?:[a-zA-Z0-9.-]{0,251}[a-zA-Z0-9])?$`)

func validListen(v string) bool {
	h, p, e := net.SplitHostPort(v)
	if e != nil || net.ParseIP(h) == nil || net.ParseIP(h).IsUnspecified() {
		return false
	}
	n, e := strconv.Atoi(p)
	return e == nil && n >= 1024 && n <= 65535
}
func configureDeployment() error {
	for k, p := range map[string]*string{"SANDRONE_LISTEN": &address, "SANDRONE_PUBLIC_HOST": &publicHost, "SANDRONE_TRUSTED_PROXY": &trustedProxy, "SANDRONE_PRIMARY_SANDBOX": &target, "SANDRONE_PRIMARY_VM": &primaryVM, "SANDRONE_CONTROLLER_HOST": &controllerHost, "SANDRONE_LABEL": &deploymentLabel} {
		if v, ok := os.LookupEnv(k); ok {
			*p = v
		}
	}
	if !validListen(address) || !hostnamePattern.MatchString(publicHost) || strings.Contains(publicHost, "..") || net.ParseIP(trustedProxy) == nil || !sandboxNamePattern.MatchString(target) || !vmNamePattern.MatchString(primaryVM) || net.ParseIP(controllerHost) == nil || !cleanAuthText(deploymentLabel, 80) {
		return errors.New("Invalid deployment settings; require an explicit non-wildcard IP:port, public HTTPS hostname, trusted proxy IP, valid primary pair and controller IP")
	}
	callbackURL = "https://" + publicHost + "/auth/callback"
	return nil
}
func deploymentJS(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	b, _ := json.Marshal(map[string]string{"sandbox": target, "vm": primaryVM, "label": deploymentLabel, "callback": callbackURL})
	_, _ = w.Write(append(append([]byte("window.SANDRONE_CONFIG="), b...), ';'))
}
