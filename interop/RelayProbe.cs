// Standalone Mono smoke test. Compile with the actual Unity project source.
// This file lives outside Assets, so System.Web.Extensions is test-only.
using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.Net;
using System.Net.Sockets;
using System.Text;
using System.Threading;
using System.Web.Script.Serialization;
using Pickle;

static class RelayProbe
{
    static readonly JavaScriptSerializer Json = new JavaScriptSerializer();
    const string Hello = "{\"op\":\"create\",\"size\":2,\"v\":1,\"court\":1,\"hero\":\"Xia\"}";

    static void Require(bool ok, string reason)
    {
        if (!ok) throw new InvalidOperationException(reason);
    }

    static void Await(Func<bool> done, string message, int timeout = 4000)
    {
        var watch = Stopwatch.StartNew();
        while (!done())
        {
            if (watch.ElapsedMilliseconds > timeout) throw new TimeoutException(message);
            Thread.Sleep(2);
        }
    }

    static Dictionary<string, object> Next(RelayClient client, string op)
    {
        string line = null;
        Await(() => client.TryRead(out line) || client.Error != null, "No " + op);
        if (line == null) client.TryRead(out line);
        Require(line != null, op + " missing, client error " + client.Error);
        var msg = Json.Deserialize<Dictionary<string, object>>(line);
        Require((string)msg["op"] == op, op + " expected, got " + msg["op"]);
        return msg;
    }

    static void Room(RelayClient client, bool ready)
    {
        var r = Next(client, "room");
        Require(!r.ContainsKey("token") && (bool)r["ready"] == ready && (int)r["court"] == 1, "Roster");
    }

    static void Play(int port, bool heartbeat)
    {
        using (var host = new RelayClient())
        using (var guest = new RelayClient())
        {
            host.Connect("127.0.0.1", port, Hello);
            var first = Next(host, "welcome");
            var room = (string)first["room"];
            Require(room.Length == 6 && (int)first["seat"] == 0, "Created room");
            Room(host, false);
            guest.Connect("localhost", port, Json.Serialize(new {op="join", v=1, hero="Kai", room}));
            var second = Next(guest, "welcome");
            var token = (string)second["token"];
            Require((int)second["seat"] == 1 && token != (string)first["token"], "Unique guest");
            Room(host, true);
            Room(guest, true);
            var payload = "小夏 / Kai " + new string('A', 5100);
            for (int i=1; i<=60; ++i)
            {
                guest.Send(Json.Serialize(new {op="input", seq=i, seat=0, data=new {tap=i==29, dx=-0.25f}}));
                var input = Next(host, "input");
                Require((int)input["seat"] == 1 && (int)input["seq"] == i, "Input order");
                if ((i&1) == 0)
                {
                    host.Send(Json.Serialize(new {op="state", seq=i, data=new {tick=i, payload}}));
                    var state = Next(guest, "state");
                    var data = (Dictionary<string, object>)state["data"];
                    Require((int)state["seat"] == 0 && (int)data["tick"] == i &&
                        (string)data["payload"] == payload, "State payload");
                }
            }
            Console.WriteLine("PASS room, 60 inputs, 30 5 KiB snapshots, UTF-8");
            if (heartbeat)
            {
                // The server will disconnect a client after 12 seconds without traffic.
                Thread.Sleep(13200);
                Require(host.Connected && guest.Connected && !host.TryRead(out _) && !guest.TryRead(out _), "Heartbeat");
                Console.WriteLine("PASS 13.2 s idle heartbeat");
            }

            var timer = Stopwatch.StartNew();
            guest.Dispose();
            Require(timer.ElapsedMilliseconds < 500, "Dispose blocked main thread");
            Room(host, false);
            guest.Connect("127.0.0.1", port, Json.Serialize(new {op="resume", v=1, room, token}));
            Require((int)Next(guest, "welcome")["seat"] == 1, "Resume seat");
            Room(host, true);
            Room(guest, true);
            guest.Send("{\"op\":\"input\",\"seq\":1,\"data\":{}}");
            Require((int)Next(host, "input")["seq"] == 1, "Resume sequence");
            guest.Send("{\"op\":\"leave\"}");
            guest.Dispose();
            Require((string)Next(host, "closed")["code"] == "left", "Graceful leave");
            Await(() => host.Error == "disconnected", "EOF");
            Console.WriteLine("PASS unexpected drop, same-seat resume, graceful leave and EOF");
            host.Connect("127.0.0.1", port, "{\"op\":\"join\",\"v\":1,\"room\":\"000000\",\"hero\":\"Kai\"}");
            Require((string)Next(host, "error")["code"] == "not_found", "Error before EOF");
        }
    }

    static void Fake(Action<RelayClient,NetworkStream> test)
    {
        var listener = new TcpListener(IPAddress.Loopback, 0);
        listener.Start();
        try
        {
            using (var c = new RelayClient())
            {
                c.Connect("127.0.0.1", ((IPEndPoint)listener.LocalEndpoint).Port, Hello);
                Await(() => listener.Pending(), "Client connection");
                using (var remote = listener.AcceptTcpClient())
                {
                    var stream = remote.GetStream();
                    stream.ReadTimeout = 3000;
                    var bytes = new List<byte>();
                    int b;
                    while ((b = stream.ReadByte()) != 10 && b>=0) bytes.Add((byte)b);
                    Require(Encoding.UTF8.GetString(bytes.ToArray()) == Hello, "Initial frame");
                    test(c,stream);
                }
            }
        }
        finally { listener.Stop(); }
    }

    static void Transport()
    {
        Fake((c,s) => {
            var bytes = Encoding.UTF8.GetBytes("{\"op\":\"room\",\"name\":\"球场\"}\r\n{\"op\":\"pong\"}\n{\"op\":\"state\"}\n");
            int split = Array.IndexOf(bytes,(byte)0xe7)+1;
            s.Write(bytes,0,split);
            Thread.Sleep(10);
            s.Write(bytes,split,bytes.Length-split);
            Require((string)Next(c,"room")["name"] == "球场", "Split code point");
            Next(c,"state");
            c.Send("{\"op\":\"ping\"}\n{}");
            Await(() => c.Error=="bad_frame","Unsafe outbound newline");
        });
        Fake((c,s) => {
            var text = new StringBuilder();
            for (int i=0; i<257; ++i) text.Append("{\"op\":\"input\"}\n");
            var bytes = Encoding.UTF8.GetBytes(text.ToString());
            s.Write(bytes,0,bytes.Length);
            Await(() => c.Error=="overflow","Bounded receive queue");
            int count = 0;
            while (c.TryRead(out _)) count++;
            Require(count==256, "No silent input loss");
        });
        Fake((c,s) => {
            var bytes = new byte[16386];
            s.Write(bytes,0,bytes.Length);
            Await(() => c.Error=="bad_frame","Peer frame length");
        });
        Fake((c,s) => {
            byte[] bytes = {123,255,125,10};
            s.Write(bytes,0,bytes.Length);
            Await(() => c.Error=="bad_frame","Invalid UTF-8");
        });
        Console.WriteLine("PASS fragmented CRLF, heartbeats, lengths, strict UTF-8, queue limit");
    }

    public static void Main(string[] args)
    {
        Play(int.Parse(args[0]), Array.IndexOf(args,"--heartbeat")>=0);
        Transport();
        Console.WriteLine("PASS RelayClient");
    }
}
