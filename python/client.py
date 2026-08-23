import grpc
import sys

from generated import bookstore_pb2
from generated import bookstore_pb2_grpc


def run():
    with grpc.insecure_channel("localhost:50051") as channel:
        stub = bookstore_pb2_grpc.BookStoreStub(channel)

        print("=" * 60)
        print("  gRPC Bookstore Client")
        print("=" * 60)

        # --- 1. List all books (Unary RPC) ---
        print("\n[1] Listing all books...")
        try:
            response = stub.ListBooks(bookstore_pb2.ListBooksRequest())
            for book in response.books:
                print(f"    {book.id} | {book.title} by {book.author} "
                      f"({book.year}) — ${book.price:.2f}")
                print(f"           Tags: {', '.join(book.tags)}")
        except grpc.RpcError as e:
            print(f"    Error: {e.code()} — {e.details()}")

        # --- 2. Get a specific book (Unary RPC) ---
        print("\n[2] Getting a book by ID...")
        if response.books:
            first_id = response.books[0].id
            try:
                book = stub.GetBook(bookstore_pb2.GetBookRequest(id=first_id))
                print(f"    Found: {book.title} by {book.author}")
            except grpc.RpcError as e:
                print(f"    Error: {e.code()} — {e.details()}")

        # --- 3. Get a non-existent book (demonstrates error handling) ---
        print("\n[3] Getting a non-existent book...")
        try:
            book = stub.GetBook(bookstore_pb2.GetBookRequest(id="nonexistent"))
            print(f"    Found: {book.title}")
        except grpc.RpcError as e:
            print(f"    Error: {e.code()} — {e.details()}")

        # --- 4. Add a new book (Unary RPC) ---
        print("\n[4] Adding a new book...")
        try:
            add_response = stub.AddBook(bookstore_pb2.AddBookRequest(
                title="Grokking System Design",
                author="Educative Team",
                year=2022,
                price=29.99,
                tags=["system-design", "interview-prep"],
            ))
            if add_response.success:
                print(f"    Added: {add_response.book.title} "
                      f"(id={add_response.book.id})")
            else:
                print("    Failed to add book")
        except grpc.RpcError as e:
            print(f"    Error: {e.code()} — {e.details()}")

        # --- 5. Server Streaming: Search books ---
        print("\n[5] Searching for 'programming' (server streaming)...")
        try:
            # The response is an iterator — each iteration is one streamed message
            results = stub.SearchBooks(
                bookstore_pb2.SearchBooksRequest(query="programming")
            )
            count = 0
            for book in results:
                count += 1
                print(f"    [stream {count}] {book.title} by {book.author}")
            print(f"    Stream complete. {count} result(s).")
        except grpc.RpcError as e:
            print(f"    Error: {e.code()} — {e.details()}")

        # --- 6. Search with deadline (demonstrates timeouts) ---
        print("\n[6] Searching with a 1-second deadline...")
        try:
            results = stub.SearchBooks(
                bookstore_pb2.SearchBooksRequest(query="a"),
                timeout=1.0,  # deadline: 1 second from now
            )
            for book in results:
                print(f"    [stream] {book.title}")
        except grpc.RpcError as e:
            print(f"    Error: {e.code()} — {e.details()}")
            if e.code() == grpc.StatusCode.DEADLINE_EXCEEDED:
                print("    (Server was too slow — deadline hit!)")

        print("\n" + "=" * 60)
        print("  All demos complete.")
        print("=" * 60)


if __name__ == "__main__":
    run()