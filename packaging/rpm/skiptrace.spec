Name:           skiptrace
Version:        1.0.0
Release:        1%{?dist}
Summary:        Test impact analysis observer helper

License:        Apache-2.0
URL:            https://github.com/besmiralia/skiptrace

%description
skiptrace ships skiptrace and skiptrace-observer. The helper is installed
with file capability cap_sys_admin+ep. RPM signatures are produced in the
Artifactory/release pipeline; this spec does not embed signing keys.

%files
%{_libexecdir}/skiptrace/skiptrace-observer
%{_bindir}/skiptrace

%post
setcap cap_sys_admin+ep %{_libexecdir}/skiptrace/skiptrace-observer || :