package web

import "crypto/tls"

func (s *Server) CertificateFor(name string) (*tls.Certificate, error) {
	return s.certificate(&tls.ClientHelloInfo{ServerName: name})
}
