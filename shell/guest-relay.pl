#!/usr/bin/perl
# Serves ADDRESS:PORT for a service that listens on the guest's loopback
# only. Each connection gets a process that copies both ways and passes on
# each side's end of input, so neither side waits for a close that already
# happened.
use strict;
use warnings;
use IO::Select;
use IO::Socket::INET;
use Socket qw(SHUT_WR);

my ($address, $port) = @ARGV;
$SIG{CHLD} = 'IGNORE';
my $listener = IO::Socket::INET->new(LocalAddr => $address, LocalPort => $port,
    Listen => 128, ReuseAddr => 1) or exit 1;
while (1) {
    my $client = $listener->accept or next;
    my $pid = fork;
    if (!defined $pid || $pid) {
        close $client;
        next;
    }
    close $listener;
    my $service = IO::Socket::INET->new(PeerAddr => '127.0.0.1', PeerPort => $port) or exit 0;
    my %peer = ($client => $service, $service => $client);
    my $open = IO::Select->new($client, $service);
    my $buffer;
    while ($open->count) {
        for my $from ($open->can_read) {
            my $to = $peer{$from};
            my $n = sysread($from, $buffer, 65536);
            if (!$n) {
                $open->remove($from);
                shutdown($to, SHUT_WR);
                next;
            }
            for (my $done = 0; $done < $n;) {
                my $written = syswrite($to, $buffer, $n - $done, $done);
                exit 0 unless defined $written;
                $done += $written;
            }
        }
    }
    exit 0;
}
